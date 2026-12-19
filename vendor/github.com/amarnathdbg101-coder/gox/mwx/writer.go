package mwx

import (
	"bufio"
	"net"
	"net/http"
	"sync"
)

var recorderPool = sync.Pool{
	New: func() any {
		return &responseRecorder{}
	},
}

// responseRecorder http.ResponseWriter ko wrap karke status code aur written bytes track karta hai.
// Yeh Unwrap(), Flush(), aur Hijack() support karta hai taaki SSE, streaming, aur WebSockets na tootein.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func newResponseRecorder(w http.ResponseWriter) *responseRecorder {
	rec := recorderPool.Get().(*responseRecorder)
	rec.ResponseWriter = w
	rec.status = http.StatusOK
	rec.bytes = 0
	rec.wroteHeader = false
	return rec
}

func releaseResponseRecorder(rec *responseRecorder) {
	if rec != nil {
		rec.ResponseWriter = nil
		recorderPool.Put(rec)
	}
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.status = code
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Unwrap Go 1.20+ http.ResponseController (Flusher, Deadline, etc.) ke saath full compatibility deta hai.
func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// Flush streaming / SSE responses ke liye underlying Flusher ko forward karta hai.
func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack WebSocket upgrades ke liye underlying Hijacker ko forward karta hai.
func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := r.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}
