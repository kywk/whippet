package corgi

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"
)

const recoveryURI = "https://corgi.internal/ext/recovery/v1"

func (c *Client) SupportsRecovery(ctx context.Context, a Agent) (bool, error) {
	if _, err := c.a2aPath(a, ""); err != nil {
		return false, err
	}
	var card Object
	_, err := c.request(ctx, "GET", strings.TrimPrefix(a.CardURL, c.base), nil, nil, &card)
	if err != nil {
		return false, err
	}
	caps, _ := card["capabilities"].(map[string]any)
	extensions, _ := caps["extensions"].([]any)
	for _, item := range extensions {
		ext, _ := item.(map[string]any)
		params, _ := ext["params"].(map[string]any)
		if ext["uri"] == recoveryURI && params["lookupByMessageId"] == true && params["retention"] == "taskLifetime" {
			return true, nil
		}
	}
	return false, nil
}

func (c *Client) requireRecovery(ctx context.Context, a Agent) error {
	ok, err := c.SupportsRecovery(ctx, a)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("recovery v1 unsupported")
	}
	return nil
}

// GetTaskByMessageID returns nil, nil for an unknown outcome. Never infer rejection.
func (c *Client) GetTaskByMessageID(ctx context.Context, a Agent, messageID string) (Object, error) {
	if messageID == "" || !utf8.ValidString(messageID) {
		return nil, errors.New("invalid message ID")
	}
	if err := c.requireRecovery(ctx, a); err != nil {
		return nil, err
	}
	path, err := c.a2aPath(a, "tasks?pageSize=1")
	if err != nil {
		return nil, err
	}
	h := a2aHeaders()
	h["A2A-Extensions"] = recoveryURI
	h["Corgi-Message-Id"] = base64.RawURLEncoding.EncodeToString([]byte(messageID))
	var page Object
	res, err := c.request(ctx, "GET", path, nil, h, &page)
	if err != nil {
		return nil, err
	}
	lookup := strings.Join(res.Header.Values("Corgi-Lookup"), ",")
	for _, uri := range strings.Split(strings.Join(res.Header.Values("A2A-Extensions"), ","), ",") {
		if strings.TrimSpace(uri) == recoveryURI {
			tasks, _ := page["tasks"].([]any)
			return recoveryTask(tasks, lookup)
		}
	}
	return nil, errors.New("missing recovery extension")
}

func recoveryTask(tasks []any, lookup string) (Object, error) {
	if tasks != nil && len(tasks) == 0 && lookup == "unknown" {
		return nil, nil
	}
	if len(tasks) == 1 && lookup == "found" {
		task, _ := tasks[0].(map[string]any)
		if id, ok := task["id"].(string); ok && segment(id) != "\x00" {
			return task, nil
		}
	}
	return nil, errors.New("invalid recovery response")
}

func (c *Client) SubscribeToTask(ctx context.Context, a Agent, id string) (*EventStream, error) {
	return c.stream(ctx, a, "tasks/"+segment(id)+":subscribe", Object{})
}
