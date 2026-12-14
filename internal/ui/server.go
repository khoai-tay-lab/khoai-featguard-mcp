package ui

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
)

//go:embed index.html
var indexHTML []byte

// Server serves a read-only view of the current repository graph.
type Server struct {
	store *graph.Store
}

// NewServer creates a dashboard backed by the repository's graph store.
func NewServer(repoRoot string) (*Server, error) {
	store, err := graph.NewStore(repoRoot)
	if err != nil {
		return nil, err
	}
	return &Server{store: store}, nil
}

// Handler exposes the embedded dashboard and live graph and UML JSON endpoints.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			if r.Method != http.MethodGet {
				methodNotAllowed(w)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(indexHTML)
		case "/api/graph":
			if r.Method != http.MethodGet {
				methodNotAllowed(w)
				return
			}
			current, err := s.store.Load(r.Context())
			if err != nil {
				http.Error(w, fmt.Sprintf("load feature graph: %v", err), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			if err := json.NewEncoder(w).Encode(current); err != nil {
				return
			}
		case "/api/uml":
			if r.Method != http.MethodGet {
				methodNotAllowed(w)
				return
			}
			diagrams, err := s.store.LoadUML(r.Context())
			if err != nil {
				http.Error(w, fmt.Sprintf("load UML diagrams: %v", err), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			if err := json.NewEncoder(w).Encode(diagrams); err != nil {
				return
			}
		default:
			http.NotFound(w, r)
		}
	})
}

func methodNotAllowed(w http.ResponseWriter) {
	w.Header().Set("Allow", http.MethodGet)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// Run listens only on IPv4 loopback and stops when ctx is canceled.
func (s *Server) Run(ctx context.Context, port int) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("dashboard server is nil")
	}
	if ctx == nil {
		return fmt.Errorf("context is nil")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("dashboard port must be between 1 and 65535")
	}
	if err := s.store.Initialize(ctx); err != nil {
		return fmt.Errorf("initialize feature graph: %w", err)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	defer listener.Close()

	httpServer := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = httpServer.Shutdown(shutdownCtx)
		case <-done:
		}
	}()
	fmt.Printf("Feature Guard dashboard: http://%s\n", addr)
	err = httpServer.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
