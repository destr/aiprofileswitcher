package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const catalogJSON = `{
  "object": "list",
  "data": [
    {
      "id": "glm-5.3",
      "name": "GLM-5.3",
      "type": "chat",
      "family": "glm",
      "capabilities": {"tools": {"supported": true}},
      "limit": {"context": 1000000},
      "cost": {"text": {"input": {"price": 1.4}, "output": {"price": 4.4}}}
    },
    {
      "id": "free-chat",
      "name": "Free Chat",
      "type": "chat",
      "capabilities": {"tools": {"supported": false}},
      "limit": {"context": 128000},
      "cost": {"text": {"input": {"price": 0}, "output": {"price": 0}}}
    },
    {
      "id": "embed",
      "name": "Embed",
      "type": "embedding",
      "capabilities": {"tools": {"supported": false}}
    }
  ]
}`

func TestOpenCodeListModels(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(catalogJSON))
	}))
	defer server.Close()

	p := NewOpenCode("opencode-go", server.URL, "opencode-go/", "secret")
	models, err := p.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("auth header = %q", gotAuth)
	}
	if len(models) != 3 {
		t.Fatalf("expected 3 models, got %d", len(models))
	}
	byID := map[string]Model{}
	for _, m := range models {
		byID[m.ID] = m
	}
	if !byID["glm-5.3"].Tools || byID["glm-5.3"].Context != 1000000 {
		t.Errorf("unexpected glm model: %#v", byID["glm-5.3"])
	}
	if !byID["free-chat"].Free {
		t.Errorf("free-chat should be free: %#v", byID["free-chat"])
	}
}

func TestOpenCodeAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"type":"AuthError","message":"bad key"}}`))
	}))
	defer server.Close()

	p := NewOpenCode("opencode-go", server.URL, "opencode-go/", "bad")
	_, err := p.ListModels(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestChatModelsFilterAndSort(t *testing.T) {
	models := []Model{
		{ID: "b", Name: "Beta", Type: "chat", Tools: true},
		{ID: "a", Name: "Alpha", Type: "chat", Tools: true},
		{ID: "c", Name: "NoTools", Type: "chat", Tools: false},
		{ID: "d", Name: "Embed", Type: "embedding"},
	}
	got := ChatModels(models, true)
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("unexpected filter result: %#v", got)
	}
}

func TestIDs(t *testing.T) {
	if got := FullID("opencode-go/", "glm-5.3"); got != "opencode-go/glm-5.3" {
		t.Fatalf("FullID = %q", got)
	}
	if got := FullID("opencode-go/", "opencode-go/glm-5.3"); got != "opencode-go/glm-5.3" {
		t.Fatalf("FullID double prefix = %q", got)
	}
	if got := BareID("opencode-go/", "opencode-go/glm-5.3"); got != "glm-5.3" {
		t.Fatalf("BareID = %q", got)
	}
}

type fakeProvider struct {
	calls int32
}

func (f *fakeProvider) ID() string     { return "fake" }
func (f *fakeProvider) Prefix() string { return "fake/" }
func (f *fakeProvider) ListModels(ctx context.Context) ([]Model, error) {
	atomic.AddInt32(&f.calls, 1)
	return []Model{{ID: "m", Name: "Model", Type: "chat", Tools: true}}, nil
}

func TestCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	p := &fakeProvider{}

	models, fromCache, err := GetModels(context.Background(), p, time.Hour, false)
	if err != nil {
		t.Fatal(err)
	}
	if fromCache || len(models) != 1 || p.calls != 1 {
		t.Fatalf("first call: cache=%v models=%d calls=%d", fromCache, len(models), p.calls)
	}

	models, fromCache, err = GetModels(context.Background(), p, time.Hour, false)
	if err != nil {
		t.Fatal(err)
	}
	if !fromCache || len(models) != 1 || p.calls != 1 {
		t.Fatalf("second call: cache=%v models=%d calls=%d", fromCache, len(models), p.calls)
	}

	_, fromCache, err = GetModels(context.Background(), p, time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	if fromCache || p.calls != 2 {
		t.Fatalf("refresh call: cache=%v calls=%d", fromCache, p.calls)
	}
}

func TestNoToken(t *testing.T) {
	if !errors.Is(ErrNoToken, ErrNoToken) {
		t.Fatal("sanity")
	}
}

func TestOpenAIListModels(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"object":"list","data":[
			{"id":"deepseek-v4-pro","name":"DeepSeek V4 Pro","context_window":1000000,
			 "api_capabilities":{"anthropic_messages":{}}},
			{"id":"deepseek-flash","name":"DeepSeek Flash","context_window":1000000,
			 "capabilities":{"tools":{"supported":true}}}
		]}`)
	}))
	defer server.Close()

	p := NewOpenAI("deepseek", server.URL, "", "secret")
	models, err := p.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if len(models) != 2 {
		t.Fatalf("got %d models: %#v", len(models), models)
	}
	if models[0].ID != "deepseek-v4-pro" || !models[0].Tools || models[0].Context != 1000000 {
		t.Errorf("unexpected first model: %#v", models[0])
	}
	if !models[1].Tools {
		t.Errorf("tools capability lost: %#v", models[1])
	}
}

func TestOllamaListModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"models":[
			{"name":"qwen3:8b","model":"qwen3:8b","capabilities":["completion","tools"],
			 "details":{"family":"qwen3","parameter_size":"8B"}},
			{"name":"nomic-embed-text:latest","model":"nomic-embed-text:latest","capabilities":["embedding"],
			 "details":{"family":"nomic-bert"}},
			{"name":"vision-chat:cloud","model":"vision-chat:cloud","capabilities":["completion","vision"],
			 "details":{"family":"vision"}}
		]}`)
	}))
	defer server.Close()

	p := NewOllama("ollama", server.URL+"/api/tags", "", "ollama")
	models, err := p.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 {
		t.Fatalf("got %d models: %#v", len(models), models)
	}
	if models[0].ID != "qwen3:8b" || !models[0].Tools || models[0].Family != "qwen3" {
		t.Errorf("unexpected first model: %#v", models[0])
	}
	if models[1].Tools {
		t.Errorf("embedding model should not support tools: %#v", models[1])
	}
	if models[2].Tools {
		t.Errorf("cloud model without the tools capability should be filtered: %#v", models[2])
	}
	chat := ChatModels(models, true)
	if len(chat) != 1 || chat[0].ID != "qwen3:8b" {
		t.Errorf("ChatModels = %#v", chat)
	}
}
