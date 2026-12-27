// Package ai talks to language models. It speaks the three ways in use: the
// Responses API of OpenAI, the Messages API of Anthropic, and the chat
// completions that nearly everything else offers (Gemini, Mistral, DeepSeek,
// OpenRouter, Ollama, LM Studio, vLLM and so on).
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The protocols.
const (
	Responses = "openai"
	Messages  = "anthropic"
	Chat      = "chat"
)

// Client is one model at one address.
type Client struct {
	Kind  string
	URL   string // such as https://api.openai.com/v1
	Key   string
	Model string
}

// Tool is something the model may ask for. Schema is a JSON schema.
type Tool struct {
	Name   string
	About  string
	Schema json.RawMessage
}

// Call is a request of the model to use a tool.
type Call struct {
	ID   string
	Name string
	Args json.RawMessage
}

// Result answers a Call.
type Result struct {
	ID     string
	Text   string
	Failed bool
}

// Turn is one step of a conversation: what the user wrote, what the model
// answered (text, calls or both), or the results of its calls.
type Turn struct {
	Role    string // user, assistant, tool
	Text    string
	Calls   []Call
	Results []Result

	// The answer as it came. Models want their own reasoning back unchanged, in
	// forms that differ between providers, so it is returned to the same model as is.
	raw  json.RawMessage
	from string
}

// Forget drops the provider's own form of a turn. It has to be done to all turns
// before any earlier one is changed, because reasoning is tied to what came before it.
func (t *Turn) Forget() { t.raw, t.from = nil, "" }

// Size is roughly how much text a turn holds.
func (t *Turn) Size() int {
	n := len(t.Text) + len(t.raw)
	for _, c := range t.Calls {
		n += len(c.Args)
	}
	for _, r := range t.Results {
		n += len(r.Text)
	}
	return n
}

func (c *Client) id() string { return c.Kind + " " + c.URL + " " + c.Model }

// CleanURL checks an address and brings it into the form the client needs.
func CleanURL(v string) (string, error) {
	v = strings.TrimRight(strings.TrimSpace(v), "/")
	for _, s := range []string{"/chat/completions", "/responses", "/messages", "/models"} {
		v = strings.TrimSuffix(v, s)
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("enter the address of the service, such as https://api.openai.com/v1")
	}
	if u.Scheme == "http" && !nearby(u.Hostname()) {
		return "", errors.New("this address is not encrypted, so others could read your mail and key on the way; use https")
	}
	return strings.TrimRight(v, "/"), nil
}

// nearby recognises this computer and the local network.
func nearby(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	host = strings.ToLower(host)
	if !strings.Contains(host, ".") {
		return true
	}
	for _, s := range []string{".local", ".lan", ".internal", ".home.arpa", ".localhost"} {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

// A redirect could carry the key and the mail to another server.
var web = &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Refused is an error answer of the service.
type Refused struct {
	Code int
	Why  string
}

func (e *Refused) Error() string {
	return fmt.Sprintf("the AI service refused (%d): %s", e.Code, e.Why)
}

// pause between tries; shorter in tests.
var pause = 2 * time.Second

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	for try := 0; ; try++ {
		r, err := http.NewRequestWithContext(ctx, method, c.URL+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		r.Header.Set("Content-Type", "application/json")
		if c.Kind == Messages {
			r.Header.Set("anthropic-version", "2026-10-21")
			r.Header.Set("x-api-key", c.Key)
		} else if c.Key != "" {
			r.Header.Set("Authorization", "Bearer "+c.Key)
		}
		w, err := web.Do(r)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var u *url.Error
			if errors.As(err, &u) {
				err = u.Err
			}
			return fmt.Errorf("the AI service could not be reached: %w", err)
		}
		b, err := io.ReadAll(io.LimitReader(w.Body, 32<<20))
		w.Body.Close()
		if err != nil {
			return fmt.Errorf("the answer of the AI service broke off: %w", err)
		}
		if w.StatusCode == 200 {
			if err := json.Unmarshal(b, out); err != nil {
				return errors.New("the address answered, but not like an AI service; check it")
			}
			return nil
		}
		if busy := w.StatusCode == 429 || w.StatusCode >= 500; busy && try < 2 {
			wait := pause << (2 * try)
			if n, err := strconv.Atoi(w.Header.Get("Retry-After")); err == nil && n > 0 {
				wait = time.Duration(n) * time.Second
			}
			if wait <= 30*time.Second {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(wait):
				}
				continue
			}
		}
		return &Refused{w.StatusCode, reason(b, w.StatusCode)}
	}
}

// reason finds the explanation in an error answer.
func reason(b []byte, code int) string {
	var many []json.RawMessage
	if json.Unmarshal(b, &many) == nil && len(many) > 0 { // Gemini wraps it in a list
		b = many[0]
	}
	var e struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	json.Unmarshal(b, &e)
	var in struct {
		Message string `json:"message"`
	}
	var s string
	if json.Unmarshal(e.Error, &in) == nil && in.Message != "" {
		s = in.Message
	} else if json.Unmarshal(e.Error, &s) != nil || s == "" {
		s = e.Message
	}
	if s == "" {
		s = http.StatusText(code)
	}
	if r := []rune(s); len(r) > 400 {
		s = string(r[:400]) + "…"
	}
	return s
}

// List names the models on offer.
func (c *Client) List(ctx context.Context) ([]string, error) {
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	path := "/models"
	if c.Kind == Messages {
		path += "?limit=1000"
	}
	if err := c.do(ctx, "GET", path, nil, &out); err != nil {
		return nil, err
	}
	l := []string{}
	for _, m := range out.Data {
		l = append(l, strings.TrimPrefix(m.ID, "models/"))
	}
	sort.Strings(l)
	return l, nil
}

var errCut = errors.New("the answer became too long and was cut off; ask for something smaller")

// Ask sends the conversation and returns the next turn of the model.
func (c *Client) Ask(ctx context.Context, system string, turns []Turn, tools []Tool) (Turn, error) {
	var t Turn
	var err error
	switch c.Kind {
	case Messages:
		t, err = c.messages(ctx, system, turns, tools)
	case Responses:
		t, err = c.responses(ctx, system, turns, tools)
	default:
		t, err = c.chat(ctx, system, turns, tools)
	}
	if err != nil {
		return t, err
	}
	t.Role, t.from = "assistant", c.id()
	t.Text = strings.TrimSpace(t.Text)
	if t.Text == "" && len(t.Calls) == 0 {
		return t, errors.New("the model gave an empty answer; try again")
	}
	return t, nil
}

type obj = map[string]any

// args makes sure that what goes back as a JSON object is one.
func args(b json.RawMessage) json.RawMessage {
	var o obj
	if json.Unmarshal(b, &o) != nil || o == nil {
		return json.RawMessage(`{}`)
	}
	return b
}

func (c *Client) messages(ctx context.Context, system string, turns []Turn, tools []Tool) (t Turn, err error) {
	var ms []obj
	for _, x := range turns {
		switch x.Role {
		case "user":
			ms = append(ms, obj{"role": "user", "content": x.Text})
		case "tool":
			var l []obj
			for _, r := range x.Results {
				o := obj{"type": "tool_result", "tool_use_id": r.ID, "content": r.Text}
				if r.Failed {
					o["is_error"] = true
				}
				l = append(l, o)
			}
			ms = append(ms, obj{"role": "user", "content": l})
		default:
			if x.raw != nil && x.from == c.id() {
				ms = append(ms, obj{"role": "assistant", "content": x.raw})
				continue
			}
			var l []obj
			if x.Text != "" {
				l = append(l, obj{"type": "text", "text": x.Text})
			}
			for _, k := range x.Calls {
				l = append(l, obj{"type": "tool_use", "id": k.ID, "name": k.Name, "input": args(k.Args)})
			}
			ms = append(ms, obj{"role": "assistant", "content": l})
		}
	}
	in := obj{"model": c.Model, "max_tokens": 16000, "system": system, "messages": ms, "cache_control": obj{"type": "ephemeral"}}
	if len(tools) > 0 {
		var l []obj
		for _, x := range tools {
			l = append(l, obj{"name": x.Name, "description": x.About, "input_schema": x.Schema})
		}
		in["tools"] = l
	}
	var out struct {
		Content json.RawMessage `json:"content"`
		Stop    string          `json:"stop_reason"`
	}
	if err = c.do(ctx, "POST", "/messages", in, &out); err != nil {
		return
	}
	var bs []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(out.Content, &bs) != nil {
		return t, errors.New("the address answered, but not like an AI service; check it")
	}
	switch out.Stop {
	case "refusal":
		return t, errors.New("the model declined to answer this")
	case "max_tokens", "model_context_window_exceeded":
		return t, errCut
	}
	for _, b := range bs {
		switch b.Type {
		case "text":
			t.Text += b.Text
		case "tool_use":
			t.Calls = append(t.Calls, Call{b.ID, b.Name, b.Input})
		}
	}
	if len(t.Calls) > 0 && out.Stop != "tool_use" { // not finished properly, so not to be trusted
		return Turn{}, errors.New("the model stopped halfway; try again")
	}
	t.raw = out.Content
	return
}

func (c *Client) responses(ctx context.Context, system string, turns []Turn, tools []Tool) (t Turn, err error) {
	var items []any
	for _, x := range turns {
		switch x.Role {
		case "user":
			items = append(items, obj{"role": "user", "content": x.Text})
		case "tool":
			for _, r := range x.Results {
				items = append(items, obj{"type": "function_call_output", "call_id": r.ID, "output": r.Text})
			}
		default:
			if x.raw != nil && x.from == c.id() {
				var l []json.RawMessage
				json.Unmarshal(x.raw, &l)
				for _, i := range l {
					items = append(items, i)
				}
				continue
			}
			if x.Text != "" {
				items = append(items, obj{"role": "assistant", "content": x.Text})
			}
			for _, k := range x.Calls {
				items = append(items, obj{"type": "function_call", "call_id": k.ID, "name": k.Name, "arguments": string(args(k.Args))})
			}
		}
	}
	// store=false: the service keeps no copy of the conversation for later calls,
	// so the reasoning travels with it, encrypted.
	in := obj{"model": c.Model, "instructions": system, "input": items, "store": false}
	if thinks.MatchString(c.Model) {
		in["include"] = []string{"reasoning.encrypted_content"}
	}
	if len(tools) > 0 {
		var l []obj
		for _, x := range tools {
			l = append(l, obj{"type": "function", "name": x.Name, "description": x.About, "parameters": x.Schema, "strict": false})
		}
		in["tools"] = l
	}
	var out struct {
		Status     string          `json:"status"`
		Output     json.RawMessage `json:"output"`
		Error      *struct{ Message string }
		Incomplete *struct{ Reason string } `json:"incomplete_details"`
	}
	if err = c.do(ctx, "POST", "/responses", in, &out); err != nil {
		return
	}
	if out.Error != nil && out.Error.Message != "" {
		return t, errors.New(out.Error.Message)
	}
	if out.Status == "incomplete" {
		if out.Incomplete != nil && out.Incomplete.Reason == "content_filter" {
			return t, errors.New("the model declined to answer this")
		}
		return t, errCut
	}
	var l []struct {
		Type      string `json:"type"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		Content   []struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Refusal string `json:"refusal"`
		} `json:"content"`
	}
	if json.Unmarshal(out.Output, &l) != nil {
		return t, errors.New("the address answered, but not like an AI service; check it")
	}
	for _, x := range l {
		switch x.Type {
		case "message":
			for _, p := range x.Content {
				t.Text += p.Text + p.Refusal
			}
		case "function_call":
			t.Calls = append(t.Calls, Call{x.CallID, x.Name, json.RawMessage(x.Arguments)})
		}
	}
	t.raw = out.Output
	return
}

// Models of OpenAI that reason; the older ones refuse to be asked for it.
var thinks = regexp.MustCompile(`^(o\d|gpt-([5-9]|\d\d))`)

var thought = regexp.MustCompile(`(?s)^\s*<think(ing)?>.*?</think(ing)?>`)

func (c *Client) chat(ctx context.Context, system string, turns []Turn, tools []Tool) (t Turn, err error) {
	ms := []any{obj{"role": "system", "content": system}}
	for _, x := range turns {
		switch x.Role {
		case "user":
			ms = append(ms, obj{"role": "user", "content": x.Text})
		case "tool":
			for _, r := range x.Results {
				ms = append(ms, obj{"role": "tool", "tool_call_id": r.ID, "content": r.Text})
			}
		default:
			if x.raw != nil && x.from == c.id() {
				ms = append(ms, x.raw)
				continue
			}
			m := obj{"role": "assistant", "content": x.Text}
			var l []obj
			for _, k := range x.Calls {
				l = append(l, obj{"id": k.ID, "type": "function", "function": obj{"name": k.Name, "arguments": string(args(k.Args))}})
			}
			if l != nil {
				m["tool_calls"] = l
			}
			ms = append(ms, m)
		}
	}
	in := obj{"model": c.Model, "messages": ms}
	if len(tools) > 0 {
		var l []obj
		for _, x := range tools {
			l = append(l, obj{"type": "function", "function": obj{"name": x.Name, "description": x.About, "parameters": x.Schema}})
		}
		in["tools"] = l
	}
	var out struct {
		Choices []struct {
			Finish  string          `json:"finish_reason"`
			Message json.RawMessage `json:"message"`
		} `json:"choices"`
	}
	if err = c.do(ctx, "POST", "/chat/completions", in, &out); err != nil {
		return
	}
	if len(out.Choices) == 0 {
		return t, errors.New("the model gave no answer")
	}
	var m struct {
		Content json.RawMessage `json:"content"`
		Refusal string          `json:"refusal"`
		Calls   []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(out.Choices[0].Message, &m) != nil {
		return t, errors.New("the address answered, but not like an AI service; check it")
	}
	switch out.Choices[0].Finish {
	case "length":
		return t, errCut
	case "content_filter":
		return t, errors.New("the model declined to answer this")
	}
	if json.Unmarshal(m.Content, &t.Text) != nil { // some send a list of parts
		var ps []struct{ Text string }
		json.Unmarshal(m.Content, &ps)
		for _, p := range ps {
			t.Text += p.Text
		}
	}
	t.Text = thought.ReplaceAllString(t.Text, "") + m.Refusal
	whole := true
	for i, k := range m.Calls {
		if k.ID == "" {
			k.ID, whole = fmt.Sprintf("call_%d_%d", len(turns), i), false
		}
		a := k.Function.Arguments
		var s string
		if json.Unmarshal(a, &s) == nil { // normally a string that holds JSON
			a = json.RawMessage(s)
		}
		t.Calls = append(t.Calls, Call{k.ID, k.Function.Name, a})
	}
	if whole {
		t.raw = echo(out.Choices[0].Message)
	}
	return
}

// echo is an answer in the form in which it may be sent back: without the fields
// that are empty or only describe it.
func echo(b json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	for k, v := range m {
		switch {
		case k == "content" || k == "role":
		case k == "annotations" || k == "audio" || k == "function_call" || k == "refusal" || string(v) == "null" || string(v) == "[]" || string(v) == `""`:
			delete(m, k)
		}
	}
	m["role"] = json.RawMessage(`"assistant"`)
	out, _ := json.Marshal(m)
	return out
}
