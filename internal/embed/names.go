package embed

import (
	"context"
	"sync"
	"time"
)

// namesURL is where the server of the name-finding model listens, one port after the local text server.
const namesURL = "http://127.0.0.1:6946"

// NameServer is the llama-server internal/hide asks for names. It starts with the first request, is shared by all of them, runs on the CPU only and stops 20 seconds after the last one.
type NameServer struct {
	mu   sync.Mutex
	proc *serverProcess
}

// NewNameServer returns the server, not yet started.
func NewNameServer() *NameServer { return &NameServer{} }

// Begin makes sure the server is up. Input: the llama-server program and the model file. Output: the server's address and the func that ends the request.
func (s *NameServer) Begin(ctx context.Context, binary, model string) (string, func(), error) {
	s.mu.Lock()
	if s.proc == nil || s.proc.binary != binary {
		if s.proc != nil {
			s.proc.Close()
		}
		args := []string{"-m", model, "--host", "127.0.0.1", "--port", "6946", "--embedding", "--pooling", "none", "-dev", "none", "-c", "2048", "-np", "4", "-t", "4", "--log-disable"}
		s.proc = newServerProcess("name finder", "name-finding server", binary, args, namesURL, 20*time.Second, 30*time.Second, 20*time.Millisecond)
	}
	proc := s.proc
	s.mu.Unlock()
	end, err := proc.begin(ctx)
	return namesURL, end, err
}

// Close stops the server for good.
func (s *NameServer) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != nil {
		s.proc.Close()
	}
}
