package public

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/ingest"
)

type admission struct {
	*ingest.Reservation
	submitted bool
}

func (h *Handler) admit(limit int64, next func(http.ResponseWriter, *http.Request, *admission)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > limit {
			response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body too large", nil)
			return
		}
		a := &admission{Reservation: h.writer.Reserve()}
		defer func() {
			if !a.submitted {
				a.Release()
			}
		}()
		query := int64(len(r.URL.RawQuery))
		declared := query + max(0, r.ContentLength)
		if err := a.ReserveDecode(declared, 0); err != nil {
			discardRejectedUpload(w, r)
			writeIngestError(w, r, err)
			return
		}
		if r.Body != nil && r.Body != http.NoBody {
			media := strings.ToLower(r.Header.Get("Content-Type"))
			body := r.Body
			r.Body = &budgetReader{ReadCloser: body, reservation: a.Reservation, declared: declared, size: query, json: media == "" || strings.HasPrefix(strings.TrimSpace(media), "application/json")}
			defer func() { r.Body = body }()
		}
		next(w, r, a)
	}
}

type budgetReader struct {
	io.ReadCloser
	reservation                *ingest.Reservation
	declared, size, structures int64
	json, quoted, escaped      bool
}

// JSON 中密集的空对象和短数组元素会在解码时膨胀。只对字符串外的结构字符
// 追加估算，语法和字段校验仍交给原解码器，避免先分配整批对象再拒绝。
func (r *budgetReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n == 0 {
		return n, err
	}
	r.size += int64(n)
	if r.json {
		for _, c := range p[:n] {
			if r.quoted {
				if r.escaped {
					r.escaped = false
				} else if c == '\\' {
					r.escaped = true
				} else if c == '"' {
					r.quoted = false
				}
				continue
			}
			switch c {
			case '"':
				r.quoted = true
			case '{', '[':
				r.structures += 384
			case ',', ':':
				r.structures += 40
			}
		}
	}
	if e := r.reservation.ReserveDecode(max(r.declared, r.size), r.structures); e != nil {
		return 0, e
	}
	return n, err
}

func memoryError(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, ingest.ErrMemoryLimit) || errors.Is(err, ingest.ErrOverloaded) {
		discardRejectedUpload(w, r)
		writeIngestError(w, r, err)
		return true
	}
	return false
}

// HTTP/1 拒绝大请求时，未读正文可能在连接关闭前一直占用内核缓冲。
// 限时丢弃已经开始上传的数据，避免连续过载时多轮缓冲叠加。HTTP/2 由协议层取消流。
func discardRejectedUpload(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor != 1 || r.ContentLength == 0 || r.Body == nil {
		return
	}
	body := r.Body
	if reader, ok := body.(*budgetReader); ok {
		// 解码中途超限，跳过预算统计，仍保留外层 MaxBytesReader 的大小限制。
		body = reader.ReadCloser
	} else if r.Header.Get("Expect") != "" {
		// 长度预检失败时不能主动读取，否则会让仍在等待 100 Continue 的客户端上传正文。
		return
	}
	controller := http.NewResponseController(w)
	if controller.SetReadDeadline(time.Now().Add(25*time.Millisecond)) != nil {
		return
	}
	n, err := io.Copy(io.Discard, io.LimitReader(body, ingest.MaxBatchBody+1))
	if err != nil || n > ingest.MaxBatchBody {
		// 保留读取期限，避免关闭请求体时再次等候慢客户端。
		w.Header().Set("Connection", "close")
		return
	}
	_ = controller.SetReadDeadline(time.Time{})
}
