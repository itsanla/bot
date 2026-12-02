package telegram

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"
)

type Client struct {
	botToken   string
	chatID     int64
	httpClient *http.Client
	uploadHTTP *http.Client
}

type sendMessageRequest struct {
	ChatID                int64  `json:"chat_id"`
	MessageThreadID       int64  `json:"message_thread_id,omitempty"`
	ReplyToMessageID      int64  `json:"reply_to_message_id,omitempty"`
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
		uploadHTTP: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

// SendMessage sends an HTML or plain text message to the configured Telegram chat
// (the General topic when the chat is a forum).
func (c *Client) SendMessage(text string) error {
	_, err := c.SendMessageToThread(0, 0, text)
	return err
}

// SendMessageToThread sends to one forum topic and returns the id of the sent message.
// A zero threadID posts to the chat itself; a zero replyTo sends a plain message.
func (c *Client) SendMessageToThread(threadID, replyTo int64, text string) (int64, error) {
	raw, err := c.call("sendMessage", sendMessageRequest{
		ChatID:                c.chatID,
		MessageThreadID:       threadID,
		ReplyToMessageID:      replyTo,
		Text:                  text,
		ParseMode:             "HTML",
		DisableWebPagePreview: true,
	})
	if err != nil {
		return 0, err
	}
	log.Printf("[Telegram] Message sent successfully to chat %d thread %d", c.chatID, threadID)
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	_ = json.Unmarshal(raw, &sent)
	return sent.MessageID, nil
}

// SendFile uploads a file to a topic as a reply to replyTo. asPhoto shows an image inline;
// Telegram rejects photos that are too large or oddly shaped, in which case the caller
// should retry with asPhoto false.
func (c *Client) SendFile(threadID, replyTo int64, name string, data []byte, caption string, asPhoto bool) error {
	method, field := "sendDocument", "document"
	if asPhoto {
		method, field = "sendPhoto", "photo"
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("chat_id", strconv.FormatInt(c.chatID, 10))
	if threadID != 0 {
		_ = w.WriteField("message_thread_id", strconv.FormatInt(threadID, 10))
	}
	if replyTo != 0 {
		_ = w.WriteField("reply_to_message_id", strconv.FormatInt(replyTo, 10))
	}
	if caption != "" {
		_ = w.WriteField("caption", caption)
		_ = w.WriteField("parse_mode", "HTML")
	}
	part, err := w.CreateFormFile(field, name)
	if err != nil {
		return fmt.Errorf("failed to build multipart body: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return fmt.Errorf("failed to build multipart body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("failed to build multipart body: %w", err)
	}

	url := fmt.Sprintf("https://api.telegram.org/bot%s/%s", c.botToken, method)
	req, err := http.NewRequest(http.MethodPost, url, &body)
	if err != nil {
		return fmt.Errorf("failed to create http request: %w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := c.uploadHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("http request to telegram failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read telegram response: %w", err)
	}
	var tgResp telegramResponse
	if err := json.Unmarshal(respBytes, &tgResp); err != nil {
		return fmt.Errorf("failed to parse telegram response (%s): %w", string(respBytes), err)
	}
	if !tgResp.OK {
		return fmt.Errorf("telegram API error [%d]: %s", tgResp.ErrorCode, tgResp.Description)
	}
	log.Printf("[Telegram] %s %q sent to chat %d thread %d", method, name, c.chatID, threadID)
	return nil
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
