package agent

import (
	"testing"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"google.golang.org/protobuf/proto"
)

func TestReadyBatchesRespectFIFOAndLimits(t *testing.T) {
	for _, kind := range []pb.Envelope_Kind{pb.Envelope_TASK, pb.Envelope_TASK_ACK, pb.Envelope_RESULT, pb.Envelope_RESULT_ACK} {
		q := make(chan *pb.Envelope, 64)
		one := &pb.Envelope{Kind: kind}
		if v, next := collectBatch(one, q); v != one || next != nil {
			t.Fatal("single")
		}
		for range 33 {
			q <- one
		}
		change := &pb.Envelope{Kind: pb.Envelope_CHANNEL_INVALIDATE}
		q <- change
		q <- one
		v, next := collectBatch(one, q)
		if next != nil || len(v.Items) != 32 || !validFrame(v, proto.Size(v)) {
			t.Fatal("count cap")
		}
		v, next = collectBatch(<-q, q)
		if next != change || len(v.Items) != 2 || len(q) != 1 || !validFrame(v, proto.Size(v)) {
			t.Fatal("crossed invalidation")
		}
		v.Items[0] = change
		if validFrame(v, proto.Size(v)) {
			t.Fatal("mixed batch")
		}
	}
}
func TestBatchByteBudgetIncludesProtobufOverhead(t *testing.T) {
	q := make(chan *pb.Envelope, 4)
	half := &pb.Envelope{Kind: pb.Envelope_TASK, Task: &pb.Task{Payload: make([]byte, maxBatchBytes/2)}}
	large := &pb.Envelope{Kind: pb.Envelope_TASK, Task: &pb.Task{Payload: make([]byte, maxBatchBytes+1)}}
	q <- half
	q <- large
	q <- half
	if v, next := collectBatch(half, q); v != half || next != half {
		t.Fatal("oversized pair")
	}
	if v, next := collectBatch(half, q); v != half || next != large {
		t.Fatal("lost oversized item")
	}
	if v, next := collectBatch(large, q); v != large || next != nil || len(q) != 1 {
		t.Fatal("large item not isolated")
	}
	if validFrame(&pb.Envelope{Kind: pb.Envelope_TASK_BATCH, Items: []*pb.Envelope{half, half}}, maxBatchBytes+1) {
		t.Fatal("oversized incoming batch")
	}
}

func TestBatchInputRejectsNestedAndExcessiveItemsBeforeDecode(t *testing.T) {
	leaf := &pb.Envelope{Kind: pb.Envelope_TASK}
	batch := &pb.Envelope{Kind: pb.Envelope_TASK_BATCH, Items: []*pb.Envelope{leaf, leaf}}
	for _, v := range []*pb.Envelope{
		{Kind: pb.Envelope_TASK_BATCH, Items: []*pb.Envelope{batch, leaf}},
		{Kind: pb.Envelope_TASK_BATCH, Items: make([]*pb.Envelope, 33)},
	} {
		raw, err := proto.Marshal(v)
		if err != nil || boundedItems(raw, false) {
			t.Fatal("malformed batch accepted", err)
		}
	}
}
