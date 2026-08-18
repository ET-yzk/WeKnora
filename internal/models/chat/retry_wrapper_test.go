package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// failingChat fails with the configured error every call.
type failingChat struct {
	err   error
	calls int
}

func (f *failingChat) GetModelName() string { return "model" }
func (f *failingChat) GetModelID() string   { return "model" }

func (f *failingChat) Chat(ctx context.Context, _ []Message, _ *ChatOptions) (*types.ChatResponse, error) {
	f.calls++
	return nil, f.err
}

func (f *failingChat) ChatStream(ctx context.Context, _ []Message, _ *ChatOptions) (<-chan types.StreamResponse, error) {
	f.calls++
	return nil, f.err
}

func TestRetryChatBackgroundRetries(t *testing.T) {
	inner := &failingChat{err: errors.New("bad_response_status_code 504")}
	w := &retryChat{inner: inner, maxRetries: 3, baseBackoff: time.Millisecond}

	ctx := types.WithBackgroundTask(context.Background())
	_, err := w.Chat(ctx, nil, nil)
	if err == nil {
		t.Fatal("expected error after retries exhausted")
	}
	if inner.calls != 4 { // initial + 3 retries
		t.Errorf("calls = %d, want 4", inner.calls)
	}
}

func TestRetryChatInteractiveNoRetry(t *testing.T) {
	inner := &failingChat{err: errors.New("bad_response_status_code 504")}
	w := &retryChat{inner: inner, maxRetries: 5, baseBackoff: time.Millisecond}

	// No background marker: must not retry.
	if _, err := w.Chat(context.Background(), nil, nil); err == nil {
		t.Fatal("expected error")
	}
	if inner.calls != 1 {
		t.Errorf("calls = %d, want 1 (interactive must not retry)", inner.calls)
	}
}

func TestRetryChatNonTransientNoRetry(t *testing.T) {
	inner := &failingChat{err: errors.New("invalid request: bad param")}
	w := &retryChat{inner: inner, maxRetries: 5, baseBackoff: time.Millisecond}

	if _, err := w.Chat(types.WithBackgroundTask(context.Background()), nil, nil); err == nil {
		t.Fatal("expected error")
	}
	if inner.calls != 1 {
		t.Errorf("calls = %d, want 1 (non-transient error must not retry)", inner.calls)
	}
}

func TestRetryChatStreamStartRetries(t *testing.T) {
	inner := &failingChat{err: errors.New("429 rate limit")}
	w := &retryChat{inner: inner, maxRetries: 2, baseBackoff: time.Millisecond}

	_, err := w.ChatStream(types.WithBackgroundTask(context.Background()), nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if inner.calls != 3 { // initial + 2 retries
		t.Errorf("calls = %d, want 3", inner.calls)
	}
}

func TestIsRetryableLLMError(t *testing.T) {
	cases := []struct {
		err   error
		retry bool
	}{
		{errors.New("bad_response_status_code 504"), true},
		{errors.New("429 too many requests"), true},
		{errors.New("request timed out"), true},
		{errors.New("connection reset"), false},
		{errors.New("invalid api key"), false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := isRetryableLLMError(tc.err); got != tc.retry {
			t.Errorf("isRetryableLLMError(%v) = %v, want %v", tc.err, got, tc.retry)
		}
	}
}

// retryAfterFailingChat fails with a retryAfterError carrying a Retry-After hint.
type retryAfterFailingChat struct {
	inner *failingChat
	ra    time.Duration
}

func (f *retryAfterFailingChat) GetModelName() string { return "model" }
func (f *retryAfterFailingChat) GetModelID() string   { return "model" }

func (f *retryAfterFailingChat) Chat(ctx context.Context, m []Message, o *ChatOptions) (*types.ChatResponse, error) {
	f.inner.calls++
	return nil, &retryAfterError{err: f.inner.err, retryAfter: f.ra}
}

func (f *retryAfterFailingChat) ChatStream(ctx context.Context, m []Message, o *ChatOptions) (<-chan types.StreamResponse, error) {
	f.inner.calls++
	return nil, &retryAfterError{err: f.inner.err, retryAfter: f.ra}
}

func TestRetryChatHonorsRetryAfter(t *testing.T) {
	// A large Retry-After (> cap) but short backoff: honoring Retry-After means
	// the call must NOT retry quickly via jittered backoff. With a 1ms base we'd
	// finish almost instantly; the cap forces a wait long enough to observe.
	inner := &retryAfterFailingChat{inner: &failingChat{err: errors.New("429 rate limit")}, ra: 10 * time.Second}
	w := &retryChat{inner: inner, maxRetries: 1, baseBackoff: time.Millisecond}

	start := time.Now()
	_, err := w.Chat(types.WithBackgroundTask(context.Background()), nil, nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error")
	}
	// Only 1 retry happens; honoring 10s (uncapped would be 10s, capped is 2m)
	// means elapsed must exceed the 1ms jittered backoff by a wide margin.
	if inner.inner.calls != 2 {
		t.Errorf("calls = %d, want 2", inner.inner.calls)
	}
	if elapsed < 500*time.Millisecond {
		t.Errorf("elapsed = %v, want >= 500ms (Retry-After should gate the retry)", elapsed)
	}
}

func TestRetryDelayPrefersRetryAfter(t *testing.T) {
	err := &retryAfterError{err: errors.New("429"), retryAfter: 5 * time.Second}
	if d := retryDelay(time.Second, 0, err); d != 5*time.Second {
		t.Errorf("retryDelay = %v, want 5s", d)
	}

	// Capped.
	errCapped := &retryAfterError{err: errors.New("429"), retryAfter: 5 * time.Minute}
	if d := retryDelay(time.Second, 0, errCapped); d != 2*time.Minute {
		t.Errorf("retryDelay capped = %v, want 2m", d)
	}

	// Fallback to jittered backoff when no hint.
	plain := errors.New("504 gateway timeout")
	d := retryDelay(time.Second, 0, plain)
	if d < 0 || d >= time.Second {
		t.Errorf("retryDelay fallback = %v, want in [0, 1s)", d)
	}
}

func TestParseRetryAfterHeader(t *testing.T) {
	cases := []struct {
		header string
		want   time.Duration
	}{
		{"", 0},
		{"5", 5 * time.Second},
		{"0", 0},
		{"-3", 0},
		{"abc", 0},
		{" 12 ", 12 * time.Second},
	}
	for _, tc := range cases {
		if got := parseRetryAfterHeader(tc.header); got != tc.want {
			t.Errorf("parseRetryAfterHeader(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}
