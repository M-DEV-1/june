package brain

import (
	"context"
	"time"

	"june/internal/agent"
	"june/internal/spend"
)

// LlamaServer answers on a llama-server June runs itself, with the model's thinking turned on. The dream shadow and the local text engine use it. Input: the server's root ("http://127.0.0.1:6944") and a hard timeout in seconds. Output: the reply's text.
func LlamaServer(baseURL string, timeoutSeconds int) Brain {
	address, _ := agent.ServerAddress(baseURL, "")
	server := agent.ModelServer{Address: address, Model: "local"}
	return spend.Wrap("local", server.Model, func(ctx context.Context, prompt string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
		defer cancel()
		return server.Text(ctx, prompt, map[string]any{"temperature": 0.7, "chat_template_kwargs": map[string]bool{"enable_thinking": true}})
	})
}
