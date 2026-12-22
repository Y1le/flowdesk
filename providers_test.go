package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type providerTransport func(*http.Request) (*http.Response, error)

func (rt providerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestAIProviderRouting(t *testing.T) {
	f := newAIFixture(t)
	for _, prefix := range []string{"FLOWDESK_OPENAI_", "FLOWDESK_DEEPSEEK_"} {
		t.Setenv(prefix+"MODELS", "shared")
		t.Setenv(prefix+"PLATFORM_KEY", newID())
		t.Setenv(prefix+"TEST_RATE", "qa")
		t.Setenv(prefix+"TEST_CREDITS", "3")
	}
	fresh := newAIService(f.a)
	calls := 0
	for _, id := range []string{"openai", "deepseek"} {
		svc := fresh.providers[id]
		f.api.providers[id] = svc
		svc.client.Transport = providerTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Header.Get("Authorization") != "Bearer "+id+"-fixture" {
				t.Fatal("wrong credential")
			}
			var payload result
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if id == "openai" && (r.URL.String() != "https://api.openai.com/v1/chat/completions" || payload["max_completion_tokens"] == nil || payload["max_tokens"] != nil) {
				t.Fatal("OpenAI request")
			}
			if id == "deepseek" && (r.URL.String() != "https://api.deepseek.com/chat/completions" || payload["max_tokens"] == nil || payload["thinking"].(map[string]any)["type"] != "disabled") {
				t.Fatal("DeepSeek request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"OK"}}]}`))}, nil
		})
	}
	f.request("PUT", "/settings", result{"provider": "unknown", "mode": "platform", "model": "shared", "version": 0}, 400)
	var prev any
	for i, id := range []string{"openai", "deepseek"} {
		save := result{"provider": id, "mode": "byok", "model": "shared", "version": i}
		if i > 0 {
			f.request("PUT", "/settings", save, 400)
		}
		save["key"] = id + "-fixture"
		cfg := f.request("PUT", "/settings", save, 200)
		if cfg["provider"] != id || cfg["ready"] != true || len(cfg["providers"].([]any)) != 3 {
			t.Fatal("wrong selection")
		}
		if i > 0 {
			f.request("POST", "/test", result{"request_id": newID(), "quote": prev}, 409)
		}
		if got := f.request("POST", "/test", result{"request_id": newID(), "quote": cfg["quote"]}, 200); got["status"] != "success" {
			t.Fatal("failed test")
		}
		prev = cfg["quote"]
	}
	if calls != 2 {
		t.Fatal("unexpected outbound call")
	}
	for i, id := range []string{"deepseek", "openai"} {
		cfg := f.request("PUT", "/settings", result{"provider": id, "mode": "platform", "model": "shared", "version": i + 2}, 200)
		m, err := f.api.selectModel(t.Context(), f.scope)
		if err != nil || m.service.provider != id || m.credential != fresh.providers[id].platformKey || cfg["has_key"] != false {
			t.Fatal("incorrect platform credential")
		}
	}
}
