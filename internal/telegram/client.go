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
	pollHTTP   *http.Client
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
		pollHTTP: &http.Client{
			Timeout: 60 * time.Second,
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

// MediaFile is one file to upload. Photo shows it inline; Telegram rejects photos that are
// too large or oddly shaped, so the caller should retry such files as documents.
type MediaFile struct {
	Name  string
	Data  []byte
	Photo bool
}

// SendFile uploads one file to a topic and returns the id of the sent message. The caption
// (HTML, at most 1024 characters) is shown under the file. A zero replyTo sends a plain message.
func (c *Client) SendFile(threadID, replyTo int64, f MediaFile, caption string) (int64, error) {
	method, field := "sendDocument", "document"
	if f.Photo {
		method, field = "sendPhoto", "photo"
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	c.writeTarget(w, threadID, replyTo)
	if caption != "" {
		_ = w.WriteField("caption", caption)
		_ = w.WriteField("parse_mode", "HTML")
	}
	part, err := w.CreateFormFile(field, f.Name)
	if err != nil {
		return 0, fmt.Errorf("failed to build multipart body: %w", err)
	}
	if _, err := part.Write(f.Data); err != nil {
		return 0, fmt.Errorf("failed to build multipart body: %w", err)
	}

	raw, err := c.upload(method, w, &body)
	if err != nil {
		return 0, err
	}
	log.Printf("[Telegram] %s %q sent to chat %d thread %d", method, f.Name, c.chatID, threadID)
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	_ = json.Unmarshal(raw, &sent)
	return sent.MessageID, nil
}

// SendMediaGroup uploads 2 to 10 files as one album and returns the id of its first message.
// All files must be photos or all documents. The caption goes on the first file.
func (c *Client) SendMediaGroup(threadID, replyTo int64, files []MediaFile, caption string) (int64, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	c.writeTarget(w, threadID, replyTo)

	type item struct {
		Type      string `json:"type"`
		Media     string `json:"media"`
		Caption   string `json:"caption,omitempty"`
		ParseMode string `json:"parse_mode,omitempty"`
	}
	items := make([]item, len(files))
	for i, f := range files {
		kind := "document"
		if f.Photo {
			kind = "photo"
		}
		items[i] = item{Type: kind, Media: fmt.Sprintf("attach://f%d", i)}
		if i == 0 && caption != "" {
			items[i].Caption = caption
			items[i].ParseMode = "HTML"
		}
		part, err := w.CreateFormFile(fmt.Sprintf("f%d", i), f.Name)
		if err != nil {
			return 0, fmt.Errorf("failed to build multipart body: %w", err)
		}
		if _, err := part.Write(f.Data); err != nil {
			return 0, fmt.Errorf("failed to build multipart body: %w", err)
		}
	}
	mediaJSON, err := json.Marshal(items)
	if err != nil {
		return 0, fmt.Errorf("failed to marshal media group: %w", err)
	}
	_ = w.WriteField("media", string(mediaJSON))

	raw, err := c.upload("sendMediaGroup", w, &body)
	if err != nil {
		return 0, err
	}
	log.Printf("[Telegram] sendMediaGroup of %d files sent to chat %d thread %d", len(files), c.chatID, threadID)
	var sent []struct {
		MessageID int64 `json:"message_id"`
	}
	_ = json.Unmarshal(raw, &sent)
	if len(sent) == 0 {
		return 0, nil
	}
	return sent[0].MessageID, nil
}

func (c *Client) writeTarget(w *multipart.Writer, threadID, replyTo int64) {
	_ = w.WriteField("chat_id", strconv.FormatInt(c.chatID, 10))
	if threadID != 0 {
		_ = w.WriteField("message_thread_id", strconv.FormatInt(threadID, 10))
	}
	if replyTo != 0 {
		_ = w.WriteField("reply_to_message_id", strconv.FormatInt(replyTo, 10))
	}
}

func (c *Client) upload(method string, w *multipart.Writer, body *bytes.Buffer) (json.RawMessage, error) {
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("failed to build multipart body: %w", err)
	}

	url := fmt.Sprintf("https://api.telegram.org/bot%s/%s", c.botToken, method)
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create http request: %w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := c.uploadHTTP.Do(req)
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
	return c.callWith(c.httpClient, method, payload)
}

func (c *Client) callWith(hc *http.Client, method string, payload interface{}) (json.RawMessage, error) {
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

	resp, err := hc.Do(req)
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

// Update is one incoming Telegram update; only plain messages are read.
type Update struct {
	UpdateID int64    `json:"update_id"`
	Message  *Message `json:"message,omitempty"`
}

// Message is the part of an incoming message the bot needs.
type Message struct {
	MessageID      int64    `json:"message_id"`
	From           *User    `json:"from,omitempty"`
	Chat           Chat     `json:"chat"`
	Text           string   `json:"text"`
	ReplyToMessage *Message `json:"reply_to_message,omitempty"`
}

type User struct {
	ID int64 `json:"id"`
}

type Chat struct {
	ID int64 `json:"id"`
}

// GetUpdates long-polls for new messages. A zero timeoutSec returns immediately.
func (c *Client) GetUpdates(offset int64, timeoutSec int) ([]Update, error) {
	raw, err := c.callWith(c.pollHTTP, "getUpdates", map[string]interface{}{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message"},
	})
	if err != nil {
		return nil, err
	}
	var updates []Update
	if err := json.Unmarshal(raw, &updates); err != nil {
		return nil, fmt.Errorf("failed to parse updates: %w", err)
	}
	return updates, nil
}
