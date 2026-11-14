package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultDeployBaseURL = "https://api.deploy.com/api/v1"
	deployModel          = "deepseek-ai/deepseek-v4.1-flash-1017"
	maxChatBody          = 1 << 20
)

var deployClient = &http.Client{Timeout: 120 * time.Second}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Messages        []ChatMessage `json:"messages"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
}

type deployRequest struct {
	Model           string        `json:"model"`
	Messages        []ChatMessage `json:"messages"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
}

type deployResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

type chatResponse struct {
	Reply string `json:"reply"`
}

// chat forwards a conversation to the Deploy-hosted DeepSeek model.
// Key: DEPLOY_API_KEY (required). Endpoint override: DEPLOY_BASE_URL.
func chat(w http.ResponseWriter, r *http.Request) {
	key := os.Getenv("DEPLOY_API_KEY")
	if key == "" {
		http.Error(w, "DEPLOY_API_KEY not set", http.StatusInternalServerError)
		return
	}
	base := strings.TrimRight(os.Getenv("DEPLOY_BASE_URL"), "/")
	if base == "" {
		base = defaultDeployBaseURL
	}

	var in chatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxChatBody)).Decode(&in); err != nil || len(in.Messages) == 0 {
		http.Error(w, "messages required", http.StatusBadRequest)
		return
	}

	body, _ := json.Marshal(deployRequest{Model: deployModel, Messages: in.Messages, ReasoningEffort: in.ReasoningEffort})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "bad request", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")

	resp, err := deployClient.Do(req)
	if err != nil {
		log.Printf("deploy request: %v", err)
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		log.Printf("deploy status %d: %s", resp.StatusCode, msg)
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}

	var out deployResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Choices) == 0 {
		http.Error(w, "invalid upstream response", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(chatResponse{Reply: out.Choices[0].Message.Content})
}
