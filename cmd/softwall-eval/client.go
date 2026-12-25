package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/openai/openai-go/v3"
	ooption "github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

// client makes the model calls, remembers every reply on disk, and stops at a spending cap or once
// the key is refused.
type client struct {
	model   string
	effort  models.ReasoningEffort
	c       openai.Client
	cache   string
	in, out float64 // USD per million tokens
	maxUSD  float64
	offline bool // answer from the saved replies only
	slots   chan struct{}
	second  *client // gives the second opinion; nil when the owner is asked instead

	mu               sync.Mutex
	refused          error
	spent            float64
	calls, cached    int
	inTokens, outTok int64
	latencies        []time.Duration
}

type cachedReply struct {
	Text   string `json:"text"`
	In     int64  `json:"in"`
	Out    int64  `json:"out"`
	Millis int64  `json:"ms"`
}

// errStopped is a call that was not made. Such an item has no answer, which is not the same as an
// answer that sends it to the owner.
var errStopped = errors.New("no answer")

var (
	errOverBudget = fmt.Errorf("%w: the -max-usd cap is reached", errStopped)
	errOffline    = fmt.Errorf("%w: no saved reply, and -offline is set", errStopped)
)

func newClient(model, key, effort, cache string, in, out, maxUSD float64, parallel int) *client {
	return &client{
		model: model, effort: models.ReasoningEffort(effort),
		c:     openai.NewClient(ooption.WithAPIKey(key), ooption.WithMaxRetries(6)),
		cache: cache, in: in, out: out, maxUSD: maxUSD, slots: make(chan struct{}, parallel),
	}
}

// judge is the judge the app has, on these models.
func (c *client) judge(salt string, looks int, skipHarm bool) softwall.Judge {
	j := softwall.Judge{Call: c.caller(salt), Looks: looks, SkipHarm: skipHarm}
	if c.second != nil {
		j.Second = c.second.caller(salt)
	}
	return j
}

// caller returns a softwall.Caller. salt separates repeat runs in the cache.
func (c *client) caller(salt string) softwall.Caller {
	return func(ctx context.Context, req softwall.Request) (string, error) {
		salt := salt
		if req.Look > 0 {
			salt += fmt.Sprintf("/%d", req.Look)
		}
		schema, err := json.Marshal(req.Schema)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		for _, s := range []string{"responses", c.model, string(c.effort), salt, req.Instructions, req.Input, string(schema)} {
			fmt.Fprintf(h, "%d:%s", len(s), s)
		}
		path := filepath.Join(c.cache, hex.EncodeToString(h.Sum(nil))[:40]+".json")
		if b, err := os.ReadFile(path); err == nil {
			var r cachedReply
			if json.Unmarshal(b, &r) == nil {
				c.count(r, true)
				return r.Text, nil
			}
		}
		if c.offline {
			return "", errOffline
		}
		c.slots <- struct{}{}
		defer func() { <-c.slots }()
		if err := c.stopped(); err != nil {
			return "", err
		}
		start := time.Now()
		r, err := c.send(ctx, req)
		if err != nil {
			return "", c.failed(err)
		}
		r.Millis = time.Since(start).Milliseconds()
		c.count(r, false)
		if b, err := json.Marshal(r); err == nil {
			if err := os.WriteFile(path, b, 0o600); err != nil {
				return "", fmt.Errorf("cache the reply: %w", err)
			}
		}
		return r.Text, nil
	}
}

func (c *client) stopped() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.maxUSD > 0 && c.spent >= c.maxUSD {
		return errOverBudget
	}
	return c.refused
}

// failed is err as the caller sees it. A key that is wrong, or out of credit, fails every call after
// this one too.
func (c *client) failed(err error) error {
	var api *openai.Error
	if !errors.As(err, &api) || (api.StatusCode != http.StatusUnauthorized && !keyIsSpent(api)) {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refused == nil {
		c.refused = fmt.Errorf("%w: the key was refused (%s)", errStopped, api.Code)
	}
	return c.refused
}

func keyIsSpent(err *openai.Error) bool {
	return err.Code == "insufficient_quota" || err.Code == "api_key_spend_limit_exceeded"
}

func (c *client) count(r cachedReply, hit bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.inTokens += r.In
	c.outTok += r.Out
	c.latencies = append(c.latencies, time.Duration(r.Millis)*time.Millisecond)
	if hit {
		c.cached++
		return
	}
	c.spent += float64(r.In)/1e6*c.in + float64(r.Out)/1e6*c.out
}

// send renders the request with the helpers a live utility call uses.
func (c *client) send(ctx context.Context, req softwall.Request) (cachedReply, error) {
	u := provider.UtilityRequest{
		Role:         provider.UtilityRoleSimple,
		Instructions: req.Instructions,
		Input:        req.Input,
		Schema:       &provider.UtilitySchema{Name: "wall_check", Description: "The answer.", Schema: req.Schema},
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	params := provider.UtilityResponsesParams(c.model, u)
	provider.ApplyOpenAIReasoning(&params, c.effort)
	resp, err := c.c.Responses.New(ctx, params)
	if err != nil {
		return cachedReply{}, err
	}
	if resp == nil {
		return cachedReply{}, errors.New("no response")
	}
	return cachedReply{Text: resp.OutputText(), In: resp.Usage.InputTokens, Out: resp.Usage.OutputTokens}, nil
}
