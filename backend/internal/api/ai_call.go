package api

// ai_call.go —— 双协议AI调用：anthropic(/v1/messages) + openai(/v1/chat/completions)。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func callAI(cfg aiModelCfg, prompt string) (string, error) {
	client := &http.Client{Timeout: 120 * time.Second}
	base := strings.TrimRight(cfg.BaseURL, "/")
	var payload []byte
	var url string
	if cfg.Protocol == "openai" {
		url = base + "/v1/chat/completions"
		payload, _ = json.Marshal(map[string]any{
			"model": cfg.Model,
			"messages": []map[string]string{{"role": "user", "content": prompt}},
		})
	} else {
		url = base + "/v1/messages"
		payload, _ = json.Marshal(map[string]any{
			"model": cfg.Model, "max_tokens": 8000,
			"messages": []map[string]string{{"role": "user", "content": prompt}},
		})
	}
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if cfg.Protocol == "openai" {
		req.Header.Set("Authorization", "Bearer "+cfg.Key)
	} else {
		req.Header.Set("x-api-key", cfg.Key)
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("AI后端返回%d", resp.StatusCode)
	}
	if cfg.Protocol == "openai" {
		var r struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		_ = json.Unmarshal(raw, &r)
		if len(r.Choices) > 0 {
			return r.Choices[0].Message.Content, nil
		}
		return "", fmt.Errorf("AI空响应")
	}
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal(raw, &r)
	var text string
	for _, blk := range r.Content {
		if blk.Type == "text" {
			text += blk.Text
		}
	}
	return text, nil
}
