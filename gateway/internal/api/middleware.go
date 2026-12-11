package api

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"os"
	"time"
)

// таймаут обработки запроса по умолчанию
const defaultRequestTimeout = 2 * time.Second

// возвращает таймаут запроса
func RequestTimeout() time.Duration {
	// формат time.Duration, например "2s", "500ms"
	if v := os.Getenv("GATEWAY_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	// при отсутствии/ошибке используется defaultRequestTimeout
	return defaultRequestTimeout
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// логирует метод, путь, код ответа и длительность
func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, rec.status, time.Since(start))
	})
}

// буферизует ответ обработчика
type captureWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
	wrote  bool
}

func newCaptureWriter() *captureWriter {
	return &captureWriter{header: http.Header{}, status: http.StatusOK}
}

func (c *captureWriter) Header() http.Header { return c.header }
func (c *captureWriter) WriteHeader(code int) {
	if !c.wrote {
		c.status = code
		c.wrote = true
	}
}
func (c *captureWriter) Write(b []byte) (int, error) {
	c.wrote = true
	return c.body.Write(b)
}

// middleware на каждый запрос ставит context.WithTimeout(timeout) и
// пробрасывает его в обработчик; обработчик выполняется в отдельной
// горутине с буферизацией ответа
func TimeoutMiddleware(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()

			capture := newCaptureWriter()
			done := make(chan struct{})
			go func() {
				next.ServeHTTP(capture, r.WithContext(ctx))
				close(done)
			}()

			select {
			case <-done:
				// обработчик успел - отдаем его ответ
				for k, vv := range capture.header {
					w.Header()[k] = vv
				}
				w.WriteHeader(capture.status)
				_, _ = w.Write(capture.body.Bytes())
			case <-ctx.Done():
				// таймаут/отмена - отдаем 504 (ctx уже отменен, SQL в горутине прервется)
				writeError(w, http.StatusGatewayTimeout, "превышен таймаут обработки запроса")
			}
		})
	}
}
