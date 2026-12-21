package handler

import (
	"log/slog"
	"net/http"
	"time"
)

// Middleware chain applied to the whole mux: logging -> recovery ->
// CORS guard. Auth is per-endpoint (handler.authed) because the login
// and health routes must stay open.

type Middleware func(http.Handler) http.Handler

// Logging emits one slog line per request with duration.
func Logging(log *slog.Logger) Middleware {
	if log == nil {
		log = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rw, r)
			log.Info("http",
				"method", r.Method, "path", r.URL.Path,
				"status", rw.status, "dur_ms", time.Since(start).Milliseconds())
		})
	}
}

// Recovery turns panics into 500s so one bad handler cannot kill the process.
func Recovery(log *slog.Logger) Middleware {
	if log == nil {
		log = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					log.Error("panic recovered", "panic", rec, "path", r.URL.Path)
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.Header().Set("X-Content-Type-Options", "nosniff")
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte("{\"code\":500,\"message\":\"internal error\"}\n"))
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// CORS allows the Java desktop client (and any same-origin browser tooling)
// to call the API. The desktop client sends no Origin, so the guard is
// permissive by design; tighten ALLOWED_ORIGINS in prod.
func CORS(allowedOrigins ...string) Middleware {
	allow := map[string]bool{}
	if len(allowedOrigins) == 0 {
		allow["*"] = true
	} else {
		for _, o := range allowedOrigins {
			allow[o] = true
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			ok := allow["*"] || (origin != "" && allow[origin])
			if ok {
				if origin == "" {
					w.Header().Set("Access-Control-Allow-Origin", "*")
				} else {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					if origin != "*" {
						w.Header().Add("Vary", "Origin")
					}
				}
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Apply runs a handler through the middleware stack in order.
func Apply(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
