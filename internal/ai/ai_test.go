package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fake answers with the given texts in turn and keeps what it was asked.
func fake(t *testing.T, answers ...string) (string, *[]string, *[]http.Header) {
	got, heads := &[]string{}, &[]http.Header{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n := len(*got)
		*got, *heads = append(*got, r.URL.Path+" "+string(b)), append(*heads, r.Header)
		if n >= len(answers) {
			t.Error("asked too often")
			n = len(answers) - 1
		}
		if code, rest, ok := strings.Cut(answers[n], "!"); ok && len(code) == 3 {
			w.WriteHeader(map[string]int{"400": 400, "401": 401, "429": 429, "503": 503}[code])
			io.WriteString(w, rest)
			return
		}
		io.WriteString(w, answers[n])
	}))
	t.Cleanup(s.Close)
	return s.URL + "/v1", got, heads
}

var tools = []Tool{{Name: "look", About: "Looks.", Schema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`)}}

// Every protocol: a tool is called, answered, and the reasoning goes back as it came.
func TestProtocols(t *testing.T) {
	for _, x := range []struct{ kind, call, end, echo, result, path, auth string }{
		{Messages, `{"stop_reason":"tool_use","content":[{"type":"thinking","thinking":"","signature":"SIG=="},{"type":"text","text":"Let me look."},{"type":"tool_use","id":"t1","name":"look","input":{"q":"x"}}]}`,
			`{"stop_reason":"end_turn","content":[{"type":"text","text":"Found."}]}`, `{"type":"thinking","thinking":"","signature":"SIG=="}`, `"tool_use_id":"t1"`, "/v1/messages", "x-api-key"},
		{Responses, `{"status":"completed","output":[{"type":"reasoning","id":"r1","encrypted_content":"SIG==","summary":[]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Let me look."}]},{"type":"function_call","call_id":"t1","name":"look","arguments":"{\"q\":\"x\"}"}]}`,
			`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Found."}]}]}`, `"encrypted_content":"SIG=="`, `"call_id":"t1","output":"one"`, "/v1/responses", "Authorization"},
		{Chat, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":"Let me look.","refusal":null,"tool_calls":[{"id":"t1","type":"function","extra_content":{"google":{"thought_signature":"SIG=="}},"function":{"name":"look","arguments":"{\"q\":\"x\"}"}}]}}]}`,
			`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"<think>hm</think>Found."}}]}`, `"thought_signature":"SIG=="`, `"tool_call_id":"t1"`, "/v1/chat/completions", "Authorization"},
	} {
		url, got, heads := fake(t, x.call, x.end, x.end)
		c := &Client{Kind: x.kind, URL: url, Key: "k123", Model: "gpt-5.6"}
		turns := []Turn{{Role: "user", Text: "find x"}}
		a, err := c.Ask(context.Background(), "be good", turns, tools)
		if err != nil || a.Text != "Let me look." || len(a.Calls) != 1 || a.Calls[0].ID != "t1" || a.Calls[0].Name != "look" || string(a.Calls[0].Args) != `{"q":"x"}` {
			t.Fatalf("%s: %+v %v", x.kind, a, err)
		}
		turns = append(turns, a, Turn{Role: "tool", Results: []Result{{ID: "t1", Text: "one"}}})
		b, err := c.Ask(context.Background(), "be good", turns, tools)
		if err != nil || b.Text != "Found." || len(b.Calls) != 0 {
			t.Fatalf("%s: %+v %v", x.kind, b, err)
		}
		if !strings.HasPrefix((*got)[1], x.path+" ") || !strings.Contains((*got)[1], x.echo) || !strings.Contains((*got)[1], x.result) {
			t.Errorf("%s sent %s", x.kind, (*got)[1])
		}
		if !strings.Contains((*heads)[0].Get(x.auth), "k123") {
			t.Errorf("%s: no key", x.kind)
		}
		// Another model does not get the reasoning of this one.
		c2 := *c
		c2.Model = "gpt-9"
		if _, err := c2.Ask(context.Background(), "be good", turns, tools); err != nil {
			t.Fatal(err)
		}
		if strings.Contains((*got)[2], "SIG==") || !strings.Contains((*got)[2], "Let me look.") || !strings.Contains((*got)[2], "t1") {
			t.Errorf("%s sent to another model %s", x.kind, (*got)[2])
		}
	}
}

func TestTrouble(t *testing.T) {
	pause = time.Millisecond
	ask := func(kind string, answers ...string) (Turn, error) {
		url, _, _ := fake(t, answers...)
		return (&Client{Kind: kind, URL: url, Model: "m"}).Ask(context.Background(), "", []Turn{{Role: "user", Text: "hi"}}, nil)
	}
	ok := `{"choices":[{"finish_reason":"stop","message":{"content":"yes"}}]}`
	if a, err := ask(Chat, "503!", "429!{}", ok); err != nil || a.Text != "yes" {
		t.Error("no second try", a, err)
	}
	_, err := ask(Chat, `401![{"error":{"message":"bad key"}}]`)
	var no *Refused
	if !errors.As(err, &no) || no.Code != 401 || no.Why != "bad key" {
		t.Error(err)
	}
	for _, x := range [][2]string{
		{Chat, `<html>`}, {Chat, `{"choices":[]}`}, {Chat, `{"choices":[{"finish_reason":"length","message":{"content":"half"}}]}`},
		{Messages, `{"stop_reason":"refusal","content":[]}`}, {Messages, `{"stop_reason":"max_tokens","content":[{"type":"text","text":"half"}]}`},
		{Messages, `{"stop_reason":"end_turn","content":[{"type":"tool_use","id":"x","name":"look","input":{}}]}`},
		{Responses, `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`}, {Responses, `{"status":"failed","error":{"message":"broken"},"output":[]}`},
	} {
		if a, err := ask(x[0], x[1]); err == nil {
			t.Errorf("%s was taken as %+v", x[1], a)
		}
	}
}

func TestNoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the mail went to another server") }))
	defer other.Close()
	s := httptest.NewServer(http.RedirectHandler(other.URL, 307))
	defer s.Close()
	if _, err := (&Client{Kind: Chat, URL: s.URL, Key: "k"}).Ask(context.Background(), "", []Turn{{Role: "user", Text: "hi"}}, nil); err == nil {
		t.Error("no error")
	}
}

func TestCleanURL(t *testing.T) {
	for in, want := range map[string]string{
		" https://api.openai.com/v1/ ": "https://api.openai.com/v1", "https://x.test/v1/chat/completions": "https://x.test/v1",
		"http://localhost:11434/v1": "http://localhost:11434/v1", "http://192.168.1.5:1234/v1": "http://192.168.1.5:1234/v1", "http://host.docker.internal:11434/v1": "http://host.docker.internal:11434/v1",
	} {
		if got, err := CleanURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "api.openai.com", "http://api.openai.com/v1", "ftp://x.test", "https://a:b@x.test", "https://x.test/v1?key=1"} {
		if got, err := CleanURL(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
}
