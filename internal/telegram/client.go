package telegram

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

type Client struct {
	botToken   string
	chatID     int64
	httpClient *http.Client
}

type sendMessageRequest struct {
	ChatID                int64  `json:"chat_id"`
	MessageThreadID       int64  `json:"message_thread_id,omitempty"`
	Text                  string `json:"text"`
	ParseMode             string `json:"parse_mode,omitempty"`
	DisableWebPagePreview bool   `json:"disable_web_page_preview,omitempty"`
}

type telegramResponse struct {
	OK          bool            `json:"ok"`
	ErrorCode   int             `json:"error_code,omitempty"`
	Description string          `json:"description,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
}

func NewClient(botToken string, chatID int64) *Client {
	return &Client{
		botToken: botToken,
		chatID:   chatID,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// SendMessage sends an HTML or plain text message to the configured Telegram chat
// (the General topic when the chat is a forum).
func (c *Client) SendMessage(text string) error {
	return c.SendMessageToThread(0, text)
}

// SendMessageToThread sends to one forum topic. A zero threadID posts to the chat itself.
func (c *Client) SendMessageToThread(threadID int64, text string) error {
	_, err := c.call("sendMessage", sendMessageRequest{
		ChatID:                c.chatID,
		MessageThreadID:       threadID,
		Text:                  text,
		ParseMode:             "HTML",
		DisableWebPagePreview: false,
	})
	if err == nil {
		log.Printf("[Telegram] Message sent successfully to chat %d thread %d", c.chatID, threadID)
	}
	return err
}

// CreateForumTopic creates a topic in the configured forum chat and returns its thread id.
// The bot needs the Manage Topics admin right.
func (c *Client) CreateForumTopic(name string) (int64, error) {
	raw, err := c.call("createForumTopic", map[string]interface{}{
		"chat_id": c.chatID,
		"name":    name,
	})
	if err != nil {
		return 0, err
	}
	var topic struct {
		MessageThreadID int64 `json:"message_thread_id"`
	}
	if err := json.Unmarshal(raw, &topic); err != nil || topic.MessageThreadID == 0 {
		return 0, fmt.Errorf("telegram createForumTopic returned no thread id: %s", string(raw))
	}
	return topic.MessageThreadID, nil
}

func (c *Client) call(method string, payload interface{}) (json.RawMessage, error) {
	url := fmt.Sprintf("https://api.telegram.org/bot%s/%s", c.botToken, method)

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal telegram request: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create http request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request to telegram failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read telegram response: %w", err)
	}

	var tgResp telegramResponse
	if err := json.Unmarshal(respBytes, &tgResp); err != nil {
		return nil, fmt.Errorf("failed to parse telegram response (%s): %w", string(respBytes), err)
	}

	if !tgResp.OK {
		return nil, fmt.Errorf("telegram API error [%d]: %s", tgResp.ErrorCode, tgResp.Description)
	}
	return tgResp.Result, nil
}
