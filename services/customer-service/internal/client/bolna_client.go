package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type OutboundCallClient interface {
	TriggerOutboundCall(ctx context.Context, phoneNumber string, userData map[string]string) (string, error)
}

type BolnaClient struct {
	baseURL    string
	apiKey     string
	agentID    string
	httpClient *http.Client
}

type bolnaCallRequest struct {
	AgentID              string            `json:"agent_id"`
	RecipientPhoneNumber string            `json:"recipient_phone_number"`
	UserData             map[string]string `json:"user_data,omitempty"`
}

type bolnaCallResponse struct {
	ExecutionID string `json:"execution_id"`
	CallID      string `json:"call_id"`
	ID          string `json:"id"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

func NewBolnaClient(baseURL, apiKey, agentID string, timeout time.Duration) *BolnaClient {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &BolnaClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  strings.TrimSpace(apiKey),
		agentID: strings.TrimSpace(agentID),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *BolnaClient) TriggerOutboundCall(ctx context.Context, phoneNumber string, userData map[string]string) (string, error) {
	if c.apiKey == "" || c.agentID == "" {
		return "", errors.New("voice support provider is not configured")
	}

	payload := bolnaCallRequest{
		AgentID:              c.agentID,
		RecipientPhoneNumber: phoneNumber,
		UserData:             userData,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal call payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/call", bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("create call request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("call provider request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read call provider response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("call provider returned status %d", resp.StatusCode)
	}

	var parsed bolnaCallResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode call provider response: %w", err)
	}

	callID := strings.TrimSpace(parsed.ExecutionID)
	if callID == "" {
		callID = strings.TrimSpace(parsed.CallID)
	}
	if callID == "" {
		callID = strings.TrimSpace(parsed.ID)
	}
	if callID == "" {
		return "", errors.New("call provider did not return a call reference")
	}

	return callID, nil
}
