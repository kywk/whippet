package main

import (
	"encoding/json"
	"net"
	"net/http"
	"time"
)

func startFixture() (modelConfig, func(), error) {
	key, err := randomSuffix()
	if err != nil {
		return modelConfig{}, nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return modelConfig{}, nil, err
	}
	model := modelConfig{
		Name: "Local model fixture", Endpoint: "http://" + listener.Addr().String() + "/v1/chat/completions",
		Model: "local-notes", Enabled: true, Credential: key,
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var request struct {
			Model    string `json:"model"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Role       string `json:"role"`
				Content    string `json:"content"`
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != model.Model || request.Stream ||
			len(request.Messages) == 0 || len(request.Tools) != 1 || request.Tools[0].Function.Name != "read_note" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		last := request.Messages[len(request.Messages)-1]
		message := map[string]any{"role": "assistant"}
		reason := "tool_calls"
		if last.Role == "tool" && last.ToolCallID == "fixture-read" {
			var note struct {
				Text string `json:"text"`
			}
			if json.Unmarshal([]byte(last.Content), &note) != nil || note.Text == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			message["content"] = "Welcome note: " + note.Text
			reason = "stop"
		} else {
			message["tool_calls"] = []map[string]any{{
				"id": "fixture-read", "type": "function",
				"function": map[string]string{"name": "read_note", "arguments": `{"note_id":"welcome"}`},
			}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": message, "finish_reason": reason}}})
	})}
	go server.Serve(listener)
	return model, func() { _ = server.Close() }, nil
}
