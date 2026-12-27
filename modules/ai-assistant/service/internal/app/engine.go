package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Talking to the model runner (Ollama's HTTP interface).

const (
	contextTokens = 4096
	answerTimeout = 10 * time.Minute
)

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (a *App) engine(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.Engine+path, r)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("model engine: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		res.Body.Close()
		return nil, fmt.Errorf("model engine answered %s: %s", res.Status, strings.TrimSpace(string(detail)))
	}
	return res, nil
}

// downloaded lists the models the engine already has.
func (a *App) downloaded(ctx context.Context) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := a.engine(ctx, "GET", "/api/tags", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("model engine reply: %w", err)
	}
	have := map[string]bool{}
	for _, m := range out.Models {
		have[m.Name] = true
	}
	return have, nil
}

// pull downloads a model, reporting how far it is (0 to 100).
func (a *App) pull(ctx context.Context, tag string, progress func(int)) error {
	res, err := a.engine(ctx, "POST", "/api/pull", map[string]any{"model": tag, "stream": true})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// The download comes in several parts, each counted on its own.
	total, done := map[string]int64{}, map[string]int64{}
	last := ""
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var line struct {
			Status, Digest, Error string
			Total, Completed      int64
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		if line.Error != "" {
			return errors.New(line.Error)
		}
		last = line.Status
		if line.Digest != "" && line.Total > 0 {
			total[line.Digest], done[line.Digest] = line.Total, line.Completed
			var t, d int64
			for k := range total {
				t, d = t+total[k], d+done[k]
			}
			progress(int(d * 100 / t))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if last != "success" {
		return errors.New("the download stopped early")
	}
	return nil
}

var (
	heading = regexp.MustCompile(`(?m)^#{1,6}[ \t]+`)
	bullet  = regexp.MustCompile(`(?m)^([ \t]*)\*[ \t]+`)
	bold    = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
)

// plain takes the formatting marks out of an answer: the pages show it as text,
// and the models add them whatever they are told.
func plain(s string) string {
	s = bullet.ReplaceAllString(s, "${1}• ")
	s = heading.ReplaceAllString(s, "")
	return strings.TrimSpace(bold.ReplaceAllString(s, "$1"))
}

// generate asks the model once. One request runs at a time: the engine has one
// processor to share, and two at once would only make both slow.
func (a *App) generate(ctx context.Context, tag string, messages []message, maxTokens int) (string, error) {
	return a.generateAs(ctx, tag, messages, maxTokens, nil)
}

// generateAs can hold the answer to a JSON schema.
func (a *App) generateAs(ctx context.Context, tag string, messages []message, maxTokens int, schema any) (string, error) {
	select {
	case a.turn <- struct{}{}:
		defer func() { <-a.turn }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	request := map[string]any{
		"model": tag, "messages": messages, "stream": false,
		// Thinking mode answers a little better but takes minutes.
		"think":   false,
		"options": map[string]any{"num_ctx": contextTokens, "temperature": 0.2, "num_predict": maxTokens},
	}
	if schema != nil {
		request["format"] = schema
		request["options"].(map[string]any)["temperature"] = 0
	}
	res, err := a.engine(ctx, "POST", "/api/chat", request)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var out struct {
		Message message `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("model engine reply: %w", err)
	}
	answer := plain(out.Message.Content)
	if answer == "" {
		return "", errors.New("the model returned nothing")
	}
	return answer, nil
}
