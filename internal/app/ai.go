package app

import (
	"encoding/json"
	"errors"
	"strings"

	"mailroom/internal/ai"
)

// AIModel is a language model the user has set up.
type AIModel struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // see package ai
	URL    string `json:"url"`
	Model  string `json:"model"`
	Key    string `json:"key,omitempty"`    // only ever inbound from the UI
	Secret string `json:"secret,omitempty"` // encrypted at rest, never sent to the UI
	HasKey bool   `json:"hasKey"`
}

// AI holds the settings of the assistant.
type AI struct {
	Models []*AIModel `json:"models"`
	Use    int64      `json:"use"`    // the model to start with
	AskAll bool       `json:"askAll"` // confirm every change, not only the serious ones
}

func (a *App) ai() *AI {
	s := &AI{}
	json.Unmarshal([]byte(a.S.Setting("ai")), s)
	if s.Models == nil {
		s.Models = []*AIModel{}
	}
	return s
}

// AISettings is what the browser may know.
func (a *App) AISettings() *AI {
	s := a.ai()
	for _, m := range s.Models {
		m.HasKey, m.Secret, m.Key = m.Secret != "", "", ""
	}
	return s
}

func (a *App) saveAI(s *AI) error {
	b, _ := json.Marshal(s)
	defer a.Event("folders", nil)
	return a.S.SetSetting("ai", string(b))
}

func (s *AI) find(id int64) *AIModel {
	for _, m := range s.Models {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// resolveAI checks a model from the UI and fills in the key if that was left blank.
func (a *App) resolveAI(s *AI, m *AIModel) error {
	var err error
	if m.URL, err = ai.CleanURL(m.URL); err != nil {
		return err
	}
	if m.Kind != ai.Responses && m.Kind != ai.Messages && m.Kind != ai.Chat {
		return errors.New("choose the kind of service")
	}
	m.Model, m.Name, m.Secret = strings.TrimSpace(m.Model), strings.TrimSpace(m.Name), ""
	if k := strings.TrimSpace(m.Key); k != "" {
		if strings.ContainsAny(k, "\r\n") {
			return errors.New("the key has a line break in it")
		}
		m.Secret = a.seal(k)
	} else if o := s.find(m.ID); o != nil && o.URL == m.URL { // never hand a saved key to a different server
		m.Secret = o.Secret
	}
	m.Key, m.HasKey = "", false
	return nil
}

func (a *App) aiClient(m *AIModel) *ai.Client {
	c := &ai.Client{Kind: m.Kind, URL: m.URL, Model: m.Model}
	if m.Secret != "" {
		c.Key = a.unseal(m.Secret)
	}
	return c
}

// AIClient returns a saved model, or the usual one when there is no such model.
func (a *App) AIClient(id int64) (*ai.Client, error) {
	s := a.ai()
	m := s.find(id)
	if m == nil {
		m = s.find(s.Use)
	}
	if m == nil && len(s.Models) > 0 {
		m = s.Models[0]
	}
	if m == nil {
		return nil, errors.New("set up an AI model first, in Settings, AI assistant")
	}
	return a.aiClient(m), nil
}

// TryAI prepares a model that may not have been saved yet.
func (a *App) TryAI(m *AIModel) (*ai.Client, error) {
	if err := a.resolveAI(a.ai(), m); err != nil {
		return nil, err
	}
	return a.aiClient(m), nil
}

func (a *App) SaveAIModel(m *AIModel) error {
	a.tmpl.Lock()
	defer a.tmpl.Unlock()
	s := a.ai()
	if err := a.resolveAI(s, m); err != nil {
		return err
	}
	if m.Model == "" {
		return errors.New("choose a model")
	}
	if m.Name == "" {
		m.Name = m.Model
	}
	if o := s.find(m.ID); o != nil {
		*o = *m
	} else {
		m.ID = 1
		for _, x := range s.Models {
			m.ID = max(m.ID, x.ID+1)
		}
		s.Models = append(s.Models, m)
	}
	if s.find(s.Use) == nil {
		s.Use = m.ID
	}
	return a.saveAI(s)
}

func (a *App) DeleteAIModel(id int64) error {
	a.tmpl.Lock()
	defer a.tmpl.Unlock()
	s := a.ai()
	keep := []*AIModel{}
	for _, m := range s.Models {
		if m.ID != id {
			keep = append(keep, m)
		}
	}
	if s.Models = keep; s.find(s.Use) == nil {
		s.Use = 0
		if len(keep) > 0 {
			s.Use = keep[0].ID
		}
	}
	return a.saveAI(s)
}

// SetAI changes which model is used and what has to be confirmed.
func (a *App) SetAI(use int64, askAll bool) error {
	a.tmpl.Lock()
	defer a.tmpl.Unlock()
	s := a.ai()
	if s.find(use) != nil {
		s.Use = use
	}
	s.AskAll = askAll
	return a.saveAI(s)
}
