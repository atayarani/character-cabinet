package concepts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errVector = errors.New("invalid embedding vector")

type runner struct {
	client *http.Client
	dir    string
	cancel context.CancelFunc
	done   chan struct{}
}

func startRunner(ctx context.Context, binary, model string) (*runner, error) {
	// A short, private socket path fits the Unix socket limit on macOS.
	dir, err := os.MkdirTemp("/tmp", "ccm-concepts-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "model.sock")
	life, cancel := context.WithCancel(ctx)
	r := &runner{dir: dir, cancel: cancel, done: make(chan struct{}), client: &http.Client{
		Timeout:       2 * time.Minute,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
		}},
	}}
	size := strconv.Itoa(tokenLimit + 64)
	cmd := exec.CommandContext(life, binary, "-m", model, "--embedding", "--host", socket, "-c", size, "-b", size, "-ub", size, "-np", "1", "--log-disable")
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "LLAMA_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	if err := cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	go func() { _ = cmd.Wait(); close(r.done) }()
	ready, stop := context.WithTimeout(life, 45*time.Second)
	defer stop()
	for ready.Err() == nil {
		if r.request(ready, "/health", nil, nil) == nil {
			return r, nil
		}
		select {
		case <-r.done:
			stop()
		case <-ready.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
	r.close()
	return nil, errors.New("local model did not start")
}

func (r *runner) close() {
	r.cancel()
	<-r.done
	r.client.CloseIdleConnections()
	_ = os.RemoveAll(r.dir)
}

func (r *runner) request(ctx context.Context, path string, input, out any) error {
	method := http.MethodGet
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		method = http.MethodPost
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://model"+path, body)
	if err != nil {
		return err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New("local model rejected a request")
	}
	if out == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return err
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
}

func (r *runner) embed(ctx context.Context, text string) ([]float32, error) {
	var tokens struct {
		Tokens []int `json:"tokens"`
	}
	if err := r.request(ctx, "/tokenize", map[string]any{"content": text, "add_special": true}, &tokens); err != nil {
		return nil, err
	}
	if len(tokens.Tokens) == 0 {
		return nil, errVector
	}
	var input any = text
	if len(tokens.Tokens) > tokenLimit {
		input = tokens.Tokens[:tokenLimit]
	}
	var reply struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := r.request(ctx, "/v1/embeddings", map[string]any{"input": input}, &reply); err != nil {
		return nil, err
	}
	if len(reply.Data) != 1 || !unitVector(reply.Data[0].Embedding) {
		return nil, errVector
	}
	return reply.Data[0].Embedding, nil
}
