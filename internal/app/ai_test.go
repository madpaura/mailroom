package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAIModels(t *testing.T) {
	a := setup(t)
	if _, err := a.AIClient(0); err == nil {
		t.Error("a model out of nowhere")
	}
	m := &AIModel{Kind: "chat", URL: "https://one.test/v1", Model: "big", Key: "sk-secret"}
	if err := a.SaveAIModel(m); err != nil {
		t.Fatal(err)
	}
	if v := a.S.Setting("ai"); strings.Contains(v, "sk-secret") {
		t.Error("the key is stored in the open")
	}
	s := a.AISettings()
	if b, _ := json.Marshal(s); strings.Contains(string(b), "secret") || len(s.Models) != 1 || !s.Models[0].HasKey || s.Models[0].Name != "big" || s.Use != 1 {
		t.Errorf("%s", b)
	}
	if c, err := a.AIClient(0); err != nil || c.Key != "sk-secret" {
		t.Error(c, err)
	}
	// A blank key keeps the old one, but only for the same server.
	if c, err := a.TryAI(&AIModel{ID: 1, Kind: "chat", URL: "https://one.test/v1/", Model: "small"}); err != nil || c.Key != "sk-secret" {
		t.Error(c, err)
	}
	if c, err := a.TryAI(&AIModel{ID: 1, Kind: "chat", URL: "https://two.test/v1", Model: "small"}); err != nil || c.Key != "" {
		t.Error("the key went to another server", c, err)
	}
	for _, x := range []*AIModel{{Kind: "chat", URL: "https://x.test"}, {Kind: "odd", URL: "https://x.test", Model: "m"}, {Kind: "chat", URL: "http://x.test", Model: "m"}} {
		if a.SaveAIModel(x) == nil {
			t.Errorf("%+v was accepted", x)
		}
	}
	if err := a.SaveAIModel(&AIModel{Name: "Two", Kind: "openai", URL: "https://two.test/v1", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	a.SetAI(2, true)
	if s := a.AISettings(); s.Use != 2 || !s.AskAll {
		t.Error(s)
	}
	a.DeleteAIModel(2)
	if s := a.AISettings(); s.Use != 1 || len(s.Models) != 1 {
		t.Error(s)
	}
}
