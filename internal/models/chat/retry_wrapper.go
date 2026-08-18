package chat

import (
	"context"
	"errors"
	"math/rand"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// retryAfterError is an error that carries a server-suggested Retry-After delay
// (from an HTTP Retry-After header). The retryChat wrapper honours it when
// present, falling back to exponential backoff otherwise.
type retryAfterError struct {
	err        error
	retryAfter time.Duration
}

func (e *retryAfterError) Error() string { return e.err.Error() }
func (e *retryAfterError) Unwrap() error { return e.err }

// RetryAfter returns the server-suggested wait, or 0 if unset.
func (e *retryAfterError) RetryAfter() time.Duration { return e.retryAfter }

// retryAfterHint lets an inner implementation advertise a preferred wait.
type retryAfterHint interface {
	RetryAfter() time.Duration
}

// parseRetryAfterHeader parses an HTTP Retry-After header value. Only the
// integer-seconds form is supported (RFC 7231 also allows HTTP-date). Returns
// 0 when unset or unparseable.
func parseRetryAfterHeader(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if secs, err := time.ParseDuration(header + "s"); err == nil {
		if secs < 0 {
			return 0
		}
		return secs
	}
	return 0
}

// retryChat wraps a Chat implementation and retries transient upstream errors
// (429 / 5xx / timeout) with exponential backoff + full jitter. Only background
// tasks (asynq workers: document parse / summary / question / graph / multimodal
// enrichment) are retried; interactive HTTP chat is passed through untouched so
// user-facing latency is never gated behind a backoff sleep. See
// types.WithBackgroundTask / types.IsBackgroundTask.
//
// The wrapper is installed as the OUTERMOST decorator (see NewChat): the retry
// sleep happens outside the per-model concurrency slot, so a waiting retry does
// not hold capacity that another task could use.
type retryChat struct {
	inner Chat
	// maxRetries is the number of retries AFTER the initial attempt.
	maxRetries int
	// baseBackoff is the exponential backoff base; attempt n sleeps a full-jitter
	// value in [0, baseBackoff<<n).
	baseBackoff time.Duration
}

func (w *retryChat) GetModelName() string { return w.inner.GetModelName() }
func (w *retryChat) GetModelID() string   { return w.inner.GetModelID() }

func (w *retryChat) Chat(ctx context.Context, messages []Message, opts *ChatOptions) (*types.ChatResponse, error) {
	if !types.IsBackgroundTask(ctx) {
		return w.inner.Chat(ctx, messages, opts)
	}

	var resp *types.ChatResponse
	var err error
	for attempt := 0; attempt <= w.maxRetries; attempt++ {
		resp, err = w.inner.Chat(ctx, messages, opts)
		if err == nil || !isRetryableLLMError(err) || attempt == w.maxRetries {
			return resp, err
		}
		backoff := retryDelay(w.baseBackoff, attempt, err)
		logger.Warnf(ctx, "[LLMRetry] background LLM call failed (attempt %d/%d), retrying in %v: %v",
			attempt+1, w.maxRetries, backoff, err)
		select {
		case <-ctx.Done():
			return resp, ctx.Err()
		case <-time.After(backoff):
		}
	}
	return resp, err
}

func (w *retryChat) ChatStream(ctx context.Context, messages []Message, opts *ChatOptions) (<-chan types.StreamResponse, error) {
	if !types.IsBackgroundTask(ctx) {
		return w.inner.ChatStream(ctx, messages, opts)
	}

	// Streaming retry is limited to failures before the stream starts; once the
	// first chunk is emitted we cannot safely rewind the consumer.
	var ch <-chan types.StreamResponse
	var err error
	for attempt := 0; attempt <= w.maxRetries; attempt++ {
		ch, err = w.inner.ChatStream(ctx, messages, opts)
		if err == nil || !isRetryableLLMError(err) || attempt == w.maxRetries {
			return ch, err
		}
		backoff := retryDelay(w.baseBackoff, attempt, err)
		logger.Warnf(ctx, "[LLMRetry] background LLM stream start failed (attempt %d/%d), retrying in %v: %v",
			attempt+1, w.maxRetries, backoff, err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
	}
	return ch, err
}

// retryDelay computes the wait before the next attempt. When the error carries
// a Retry-After hint (e.g. an HTTP 429 with Retry-After header), that duration
// is honoured (capped to a sane maximum); otherwise a full-jitter exponential
// backoff in [0, base<<attempt) is used.
func retryDelay(base time.Duration, attempt int, err error) time.Duration {
	var hint retryAfterHint
	if errors.As(err, &hint) {
		if ra := hint.RetryAfter(); ra > 0 {
			// Respect the server's suggestion, but never sleep unboundedly.
			const maxRetryAfterWait = 2 * time.Minute
			if ra > maxRetryAfterWait {
				ra = maxRetryAfterWait
			}
			return ra
		}
	}
	return retryBackoff(base, attempt)
}

// retryBackoff returns a full-jitter backoff in [0, base<<attempt).
func retryBackoff(base time.Duration, attempt int) time.Duration {
	maxBackoff := base * time.Duration(1<<attempt)
	if maxBackoff <= 0 {
		return 0
	}
	return time.Duration(rand.Int63n(int64(maxBackoff)))
}

// retryableErrorMarkers are substrings that indicate a transient (retryable)
// upstream LLM error.
var retryableErrorMarkers = []string{
	"429", "504", "rate limit",
	"500", "502", "503",
	"timeout", "timed out", "overloaded", "temporarily unavailable",
	"bad_response_status_code",
}

// isRetryableLLMError checks whether an upstream error is likely transient and
// worth retrying.
func isRetryableLLMError(err error) bool {
	if err == nil {
		return false
	}
	errStr := strings.ToLower(err.Error())
	for _, marker := range retryableErrorMarkers {
		if strings.Contains(errStr, marker) {
			return true
		}
	}
	return false
}

// wrapChatRetry installs the background retry decorator as the outermost Chat
// wrapper. maxRetries <= 0 or baseBackoff <= 0 disables retrying.
func wrapChatRetry(c Chat, maxRetries int, baseBackoff time.Duration, err error) (Chat, error) {
	if err != nil || c == nil {
		return c, err
	}
	if maxRetries <= 0 || baseBackoff <= 0 {
		return c, nil
	}
	return &retryChat{inner: c, maxRetries: maxRetries, baseBackoff: baseBackoff}, nil
}
