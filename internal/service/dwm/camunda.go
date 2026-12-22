package dwm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// userAgent is explicit because the WAF in front of AlurKerja rejects library defaults.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"

var errTaskGone = errors.New("task is no longer open")

type camundaTask struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Assignee          string `json:"assignee"`
	TaskDefinitionKey string `json:"taskDefinitionKey"`
	Created           string `json:"created"`
}

type camundaVar struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// camundaClient talks to the Camunda engine REST API with basic auth.
type camundaClient struct {
	baseURL  string
	user     string
	password string
	http     *http.Client
}

func newCamundaClient(baseURL, user, password string) *camundaClient {
	return &camundaClient{
		baseURL:  strings.TrimRight(baseURL, "/"),
		user:     user,
		password: password,
		http:     &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *camundaClient) do(ctx context.Context, method, path string, body interface{}) ([]byte, int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rd)
	if err != nil {
		return nil, 0, err
	}
	req.SetBasicAuth(c.user, c.password)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return data, resp.StatusCode, err
}

// OpenTasks lists the open tasks of one assignee created since the given instant.
func (c *camundaClient) OpenTasks(ctx context.Context, assignee, processKey, tenantID string, createdAfter time.Time) ([]camundaTask, error) {
	q := url.Values{}
	q.Set("assignee", assignee)
	q.Set("processDefinitionKey", processKey)
	q.Set("tenantIdIn", tenantID)
	q.Set("createdAfter", createdAfter.Format("2006-01-02T15:04:05.000-0700"))
	q.Set("sortBy", "created")
	q.Set("sortOrder", "asc")
	data, status, err := c.do(ctx, http.MethodGet, "/task?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("camunda list tasks: HTTP %d: %s", status, clipText(string(data), 200))
	}
	var tasks []camundaTask
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil, fmt.Errorf("camunda list tasks: %w", err)
	}
	return tasks, nil
}

// GetTask returns one open task, or errTaskGone when it was completed or removed.
func (c *camundaClient) GetTask(ctx context.Context, id string) (*camundaTask, error) {
	data, status, err := c.do(ctx, http.MethodGet, "/task/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, errTaskGone
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("camunda get task: HTTP %d: %s", status, clipText(string(data), 200))
	}
	var t camundaTask
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Variables returns the variables of a task as raw JSON values.
func (c *camundaClient) Variables(ctx context.Context, id string) (map[string]camundaVar, error) {
	data, status, err := c.do(ctx, http.MethodGet, "/task/"+url.PathEscape(id)+"/variables?deserializeValues=false", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("camunda task variables: HTTP %d: %s", status, clipText(string(data), 200))
	}
	vars := map[string]camundaVar{}
	if err := json.Unmarshal(data, &vars); err != nil {
		return nil, err
	}
	return vars, nil
}

// Complete submits the task with String variables, the same way the App form does.
func (c *camundaClient) Complete(ctx context.Context, id string, vars map[string]string) error {
	typed := make(map[string]map[string]string, len(vars))
	for k, v := range vars {
		typed[k] = map[string]string{"value": v, "type": "String"}
	}
	data, status, err := c.do(ctx, http.MethodPost, "/task/"+url.PathEscape(id)+"/complete", map[string]interface{}{"variables": typed})
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return errTaskGone
	}
	if status/100 != 2 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Message == "" {
			e.Message = string(data)
		}
		return fmt.Errorf("camunda complete: HTTP %d: %s", status, clipText(e.Message, 300))
	}
	return nil
}

func (v camundaVar) text() string {
	var s string
	if json.Unmarshal(v.Value, &s) == nil {
		return s
	}
	return strings.Trim(string(v.Value), `"`)
}

func clipText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
