// server.go talks to any server with the common chat-completions API: llama-server, Ollama, vLLM, LM Studio, OpenRouter and most hosted ones.
package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"june/internal/spend"
	"june/internal/util"
)

// ProviderServer is the owner's own model server, by the id GET /brains publishes.
const ProviderServer = "server"

// ModelServer is one chat-completions server. Address ends where /chat/completions and /models begin, Model may be empty for a server that runs only one, and Key is sent nowhere but Address.
type ModelServer struct{ Address, Model, Key string }

// OwnerError is a failure with a sentence for the owner. Say is that sentence and Err is the cause, for the log.
type OwnerError struct {
	Say string
	Err error
}

func (e *OwnerError) Error() string { return e.Say + ": " + e.Err.Error() }
func (e *OwnerError) Unwrap() error { return e.Err }

// serverReplyLimit is the most of one answer June reads.
const serverReplyLimit = 4 << 20

// serverHTTP gives up on a server that is off in three seconds. It follows no redirect, so the key and the prompt are sent only to the address the owner typed, through their proxy when the environment names one.
var serverHTTP = &http.Client{
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		IdleConnTimeout:     time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// nearHost reports whether a host is this computer or one on its own network: a loopback or private address, or a name with no dot.
func nearHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return !strings.Contains(host, ".")
}

// Near reports whether the server is on this computer or the owner's own network, so text sent to it needs no hiding.
func (s ModelServer) Near() bool {
	u, err := url.Parse(s.Address)
	return err == nil && nearHost(u.Hostname())
}

// ServerAddress completes what the owner typed: "localhost:11434" becomes "http://localhost:11434/v1" and "openrouter.ai/api/v1" gets https. Input: the address and the key it would be sent. Output: the address, "" for an empty one, or an error when it is not a web address or the key would travel unencrypted beyond the owner's network.
func ServerAddress(typed, key string) (string, error) {
	typed = strings.TrimRight(strings.TrimSpace(typed), "/")
	if typed == "" {
		return "", nil
	}
	bare := !strings.Contains(typed, "://")
	if bare {
		typed = "https://" + typed
	}
	u, err := url.Parse(typed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("That is not a server address. It looks like http://127.0.0.1:11434/v1.")
	}
	if bare && nearHost(u.Hostname()) {
		u.Scheme = "http"
	}
	if key != "" && u.Scheme == "http" && !nearHost(u.Hostname()) {
		return "", errors.New("June will not send a key over http to another network. Use an https address.")
	}
	u.Path = cmp.Or(strings.TrimSuffix(u.Path, "/chat/completions"), "/v1")
	return u.String(), nil
}

// call sends one request and decodes the JSON answer into out. Input: the path under Address and the body, nil for a GET. Output: an OwnerError when it failed.
func (s ModelServer) call(ctx context.Context, path string, body map[string]any, out any) error {
	method, payload := http.MethodGet, []byte(nil)
	if body != nil {
		method = http.MethodPost
		payload, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.Address+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.Key != "" {
		req.Header.Set("Authorization", "Bearer "+s.Key)
	}
	resp, err := serverHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("model server: %w", err)
		}
		return &OwnerError{"Your model server is not answering. Start it, or check its address in Settings → Models and accounts.", err}
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		if err := json.NewDecoder(io.LimitReader(resp.Body, serverReplyLimit)).Decode(out); err != nil {
			return fmt.Errorf("model server: could not read the answer: %w", err)
		}
		return nil
	}
	said := util.BodySnippet(resp.Body)
	if s.Key != "" {
		said = strings.ReplaceAll(said, s.Key, "[key]")
	}
	wait, _ := util.ParseRetryAfter(resp.Header, time.Now())
	refused := codexHTTPError{From: "model server", Code: resp.StatusCode, Body: said, RetryAfter: wait}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return &OwnerError{"Your model server refused the key. Check it in Settings → Models and accounts.", refused}
	}
	return &OwnerError{"Your model server said: " + util.RunesEllipsis(cmp.Or(said, resp.Status), 160), refused}
}

// Models lists the models the server offers, and gives up after ten seconds.
func (s ModelServer) Models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	ids := []string{}
	err := s.call(ctx, "/models", nil, &list)
	for _, m := range list.Data {
		ids = append(ids, m.ID)
	}
	return ids, err
}

// chatToolCall is one tool call as this API spells it.
type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// chatReply is the part of one answer June reads.
type chatReply struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content   string         `json:"content"`
			ToolCalls []chatToolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Total      int `json:"total_tokens"`
	} `json:"usage"`
}

// chat asks for one whole answer. Input: the messages, and any other fields of the request.
func (s ModelServer) chat(ctx context.Context, messages []map[string]any, extra map[string]any) (chatReply, error) {
	body := map[string]any{"messages": messages, "stream": false}
	if s.Model != "" {
		body["model"] = s.Model
	}
	maps.Copy(body, extra)
	var reply chatReply
	if err := s.call(ctx, "/chat/completions", body, &reply); err != nil {
		return reply, err
	}
	if len(reply.Choices) == 0 {
		return reply, errors.New("model server: the response held no choices")
	}
	return reply, nil
}

// Text answers one prompt. Input: the prompt and any other request fields. Output: the answer, or ErrNoAnswer when the model said nothing.
func (s ModelServer) Text(ctx context.Context, prompt string, extra map[string]any) (string, error) {
	reply, err := s.chat(ctx, []map[string]any{{"role": "user", "content": prompt}}, extra)
	if err != nil {
		return "", err
	}
	spend.Report(ctx, reply.Model, reply.Usage.Prompt, 0, reply.Usage.Completion)
	text := strings.TrimSpace(reply.Choices[0].Message.Content)
	if text == "" {
		return "", fmt.Errorf("model server: the reply held no text: %w", ErrNoAnswer)
	}
	return text, nil
}

// round is codexClient.round for a chat-completions server, so both run June's tools through the one loop in askWithTools.
func (s ModelServer) round(ctx context.Context, instructions string, input []any, tools []codexTool, _ string, _ func(string, map[string]any)) (codexRound, error) {
	extra := map[string]any{}
	if len(tools) > 0 {
		offered := make([]map[string]any, len(tools))
		for i, t := range tools {
			offered[i] = map[string]any{"type": "function", "function": t}
		}
		extra["tools"] = offered
	}
	messages, err := chatMessages(instructions, input)
	if err != nil {
		return codexRound{}, err
	}
	reply, err := s.chat(ctx, messages, extra)
	// A model that cannot see is asked once more in words. llama-server refuses a picture with a 500, the others with a 4xx.
	var refused codexHTTPError
	if errors.As(err, &refused) && refused.Code != http.StatusTooManyRequests && dropPictures(messages) {
		reply, err = s.chat(ctx, messages, extra)
	}
	if err != nil {
		return codexRound{}, err
	}
	msg := reply.Choices[0].Message
	out := codexRound{Text: msg.Content, Model: reply.Model}
	out.Usage.InputTokens, out.Usage.OutputTokens, out.Usage.TotalTokens = reply.Usage.Prompt, reply.Usage.Completion, reply.Usage.Total
	echo := func(item map[string]any) {
		raw, _ := json.Marshal(item)
		out.Items = append(out.Items, raw)
	}
	if msg.Content != "" {
		echo(map[string]any{"type": "message", "role": "assistant", "content": []map[string]any{{"text": msg.Content}}})
	}
	// One call a round, as the Codex path asks for: each acts on the screen the one before it left.
	if len(msg.ToolCalls) > 0 {
		c := msg.ToolCalls[0]
		c.ID = cmp.Or(c.ID, fmt.Sprintf("call_%d", len(input)))
		out.Calls = []codexCall{{CallID: c.ID, Name: c.Function.Name, Arguments: c.Function.Arguments}}
		echo(map[string]any{"type": "function_call", "call_id": c.ID, "name": c.Function.Name, "arguments": c.Function.Arguments})
	}
	return out, nil
}

// dropPictures puts a short note in place of each picture. Output: whether there was one.
func dropPictures(messages []map[string]any) (dropped bool) {
	for _, m := range messages {
		if _, picture := m["content"].([]map[string]any); picture {
			m["content"], dropped = "[A picture this model cannot see. Use observe_screen to read the screen as text.]", true
		}
	}
	return dropped
}

// chatMessages turns the tool loop's items into this API's messages. Input: the instruction and the items.
func chatMessages(instructions string, input []any) ([]map[string]any, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var items []struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []struct {
			Text     string `json:"text"`
			ImageURL string `json:"image_url"`
		} `json:"content"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		Output    string `json:"output"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	messages := []map[string]any{{"role": "system", "content": instructions}}
	for _, it := range items {
		switch it.Type {
		case "function_call":
			call := chatToolCall{ID: it.CallID, Type: "function"}
			call.Function.Name, call.Function.Arguments = it.Name, cmp.Or(it.Arguments, "{}")
			last := messages[len(messages)-1]
			if last["role"] != "assistant" {
				last = map[string]any{"role": "assistant", "content": ""}
				messages = append(messages, last)
			}
			last["tool_calls"] = []chatToolCall{call}
		case "function_call_output":
			messages = append(messages, map[string]any{"role": "tool", "tool_call_id": it.CallID, "content": it.Output})
		case "message":
			var texts []string
			var content any
			for _, part := range it.Content {
				texts = append(texts, part.Text)
				if part.ImageURL != "" {
					content = []map[string]any{{"type": "image_url", "image_url": map[string]any{"url": part.ImageURL}}}
				}
			}
			if content == nil {
				content = strings.Join(texts, "\n\n")
			}
			messages = append(messages, map[string]any{"role": it.Role, "content": content})
		}
	}
	return messages, nil
}

// ServerBrain is the asker behind the "server" brain: the owner's own server and nothing else.
type ServerBrain struct{ Agent *Agent }

// AskText answers the question on the owner's own server.
func (b ServerBrain) AskText(ctx context.Context, question string) (TurnTrace, error) {
	return b.Agent.askServer(ctx, nil, question)
}

// AskTextWith answers the question with the conversation so far on the owner's own server.
func (b ServerBrain) AskTextWith(ctx context.Context, history History, question string) (TurnTrace, error) {
	return b.Agent.askServer(ctx, history, question)
}

// askServer answers the question on the owner's own server.
func (a *Agent) askServer(ctx context.Context, history History, question string) (TurnTrace, error) {
	s := ConfiguredServer()
	return a.askWithTools(ctx, toolModel{ProviderServer, s.Model, s.round}, history, question)
}
