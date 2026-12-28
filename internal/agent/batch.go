package agent

import (
	"sync/atomic"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const (
	maxBatchItems = 32
	maxBatchBytes = 256 << 10
)

func batchKind(kind pb.Envelope_Kind) pb.Envelope_Kind {
	switch kind {
	case pb.Envelope_TASK:
		return pb.Envelope_TASK_BATCH
	case pb.Envelope_TASK_ACK:
		return pb.Envelope_TASK_ACK_BATCH
	case pb.Envelope_RESULT:
		return pb.Envelope_RESULT_BATCH
	case pb.Envelope_RESULT_ACK:
		return pb.Envelope_RESULT_ACK_BATCH
	}
	return pb.Envelope_UNKNOWN
}

// 只合并已经就绪的相邻同类帧。读到配置、失效通知或超出预算的消息时留给下一轮，不能重新入队改变顺序。
func collectBatch(first *pb.Envelope, ready <-chan *pb.Envelope) (*pb.Envelope, *pb.Envelope) {
	kind := batchKind(first.Kind)
	if kind == pb.Envelope_UNKNOWN || len(ready) == 0 {
		return first, nil
	}
	frame := &pb.Envelope{Kind: kind, Items: []*pb.Envelope{first}}
	size := proto.Size(frame)
	if size >= maxBatchBytes {
		return first, nil
	}
	var pending *pb.Envelope
loop:
	for len(frame.Items) < maxBatchItems {
		select {
		case next := <-ready:
			// repeated Envelope items = 17，每项包括字段标记、长度和消息本身。
			size += protowire.SizeTag(17) + protowire.SizeBytes(proto.Size(next))
			if next.Kind != first.Kind || size > maxBatchBytes {
				pending = next
				break loop
			}
			frame.Items = append(frame.Items, next)
		default:
			break loop
		}
	}
	if len(frame.Items) == 1 {
		return first, pending
	}
	return frame, pending
}

// 在 Protobuf 分配重复子消息之前检查数量和字节上限，避免大单帧额度被嵌套批次占用。
func boundedItems(raw []byte, child bool) bool {
	size, count := len(raw), 0
	for len(raw) > 0 {
		number, kind, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return false
		}
		raw = raw[n:]
		if number == 17 {
			count++
			if child || size > maxBatchBytes || count > maxBatchItems || kind != protowire.BytesType {
				return false
			}
			item, n := protowire.ConsumeBytes(raw)
			if n < 0 || !boundedItems(item, true) {
				return false
			}
			raw = raw[n:]
			continue
		}
		n = protowire.ConsumeFieldValue(number, kind, raw)
		if n < 0 {
			return false
		}
		raw = raw[n:]
	}
	return true
}

func validFrame(v *pb.Envelope, size int) bool {
	switch v.Kind {
	case pb.Envelope_TASK_BATCH, pb.Envelope_TASK_ACK_BATCH, pb.Envelope_RESULT_BATCH, pb.Envelope_RESULT_ACK_BATCH:
		if len(v.Items) < 2 || len(v.Items) > maxBatchItems || size > maxBatchBytes {
			return false
		}
		for _, item := range v.Items {
			if item == nil || len(item.Items) > 0 || batchKind(item.Kind) != v.Kind {
				return false
			}
		}
		return true
	default:
		return len(v.Items) == 0
	}
}

type batchStats struct {
	frames, items atomic.Uint64
	metrics       *batchMetrics
}
type batchMetrics struct {
	frames *prometheus.CounterVec
	sizes  *prometheus.HistogramVec
}

func newBatchMetrics(registry *prometheus.Registry) *batchMetrics {
	m := &batchMetrics{
		frames: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_agent_batch_frames_total", Help: "V4 batch frames sent or received by the hub."}, []string{"kind"}),
		sizes:  prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "notifyrelay_agent_batch_size", Help: "Entries per V4 batch frame.", Buckets: []float64{2, 4, 8, 16, 32}}, []string{"kind"}),
	}
	if registry != nil {
		registry.MustRegister(m.frames, m.sizes)
	}
	return m
}
func (s *batchStats) observe(v *pb.Envelope) {
	if len(v.Items) == 0 || s.metrics == nil {
		return
	}
	s.items.Add(uint64(len(v.Items)))
	s.frames.Add(1)
	label := v.Kind.String()
	s.metrics.frames.WithLabelValues(label).Inc()
	s.metrics.sizes.WithLabelValues(label).Observe(float64(len(v.Items)))
}
