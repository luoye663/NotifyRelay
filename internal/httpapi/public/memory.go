package public

import (
	"errors"
	"io"
	"net/http"
	"strings"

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
		writeIngestError(w, r, err)
		return true
	}
	return false
}
