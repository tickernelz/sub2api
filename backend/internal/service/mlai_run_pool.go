package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	mlaiRunReuseExpiryMargin = 15 * time.Minute
	mlaiRunIdleTTL           = 30 * time.Minute
	mlaiRunTokenBudgetCap    = 36_000_000
	mlaiRunMaxRequests       = 450
	mlaiRunMaxInflight       = 4
	mlaiRunMaxOpen           = 32
	mlaiRunSweepInterval     = time.Minute
	mlaiRunStartTimeout      = 2 * time.Minute
)

const (
	mlaiRunRejectedNone  = ""
	mlaiRunRejectedError = "error"
	mlaiRunRejectedLimit = "limited"
)

var errMLAIRunPoolClosed = errors.New("mlai run pool is closed")

type mlaiRunKey struct {
	accountID int64
	model     string
}

type mlaiRunEntry struct {
	key         mlaiRunKey
	account     *Account
	run         *mlai.StartResult
	expiresAt   time.Time
	lastUsed    time.Time
	sequence    uint64
	tokensUsed  int64
	calls       int
	requests    int
	inflight    int
	failed      int
	stopped     int
	limited     bool
	rejected    bool
	interrupted bool
	closed      bool
	finished    bool
}

func (e *mlaiRunEntry) reusable(now time.Time) bool {
	if e == nil || e.closed || e.limited {
		return false
	}
	if e.tokensUsed >= mlaiRunTokenBudgetCap {
		return false
	}
	if e.requests >= mlaiRunMaxRequests {
		return false
	}
	if !e.expiresAt.IsZero() && e.expiresAt.Sub(now) <= mlaiRunReuseExpiryMargin {
		return false
	}
	return now.Sub(e.lastUsed) < mlaiRunIdleTTL
}

func (e *mlaiRunEntry) finishState() string {
	switch {
	case e.interrupted:
		return "interrupted"
	case e.limited:
		return "limited"
	case e.rejected:
		return "error"
	case e.calls > 0:
		return "completed"
	case e.stopped > 0:
		return "stopped"
	case e.failed > 0:
		return "error"
	default:
		return "completed"
	}
}

type mlaiRunFinish struct {
	account *Account
	run     *mlai.StartResult
	state   string
	usage   mlai.FinishUsage
}

type mlaiRunStart struct {
	done chan struct{}
	err  error
}

type mlaiRunPool struct {
	mu       sync.Mutex
	entries  map[mlaiRunKey][]*mlaiRunEntry
	starting map[mlaiRunKey]*mlaiRunStart
	sequence uint64
	closed   bool
	stopOnce sync.Once
	stopCh   chan struct{}
	now      func() time.Time
}

func newMLAIRunPool() *mlaiRunPool {
	return &mlaiRunPool{
		entries:  make(map[mlaiRunKey][]*mlaiRunEntry),
		starting: make(map[mlaiRunKey]*mlaiRunStart),
		stopCh:   make(chan struct{}),
		now:      time.Now,
	}
}

func (p *mlaiRunPool) clock() time.Time {
	if p != nil && p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *mlaiRunPool) addLocked(entry *mlaiRunEntry) {
	p.sequence++
	entry.sequence = p.sequence
	p.entries[entry.key] = append(p.entries[entry.key], entry)
}

func (p *mlaiRunPool) detachLocked(entry *mlaiRunEntry, interrupted bool) *mlaiRunFinish {
	if entry == nil {
		return nil
	}
	if interrupted {
		entry.interrupted = true
	}
	entry.closed = true
	if entry.inflight > 0 || entry.finished {
		return nil
	}
	entry.finished = true
	return &mlaiRunFinish{
		account: entry.account,
		run:     entry.run,
		state:   entry.finishState(),
		usage:   mlai.FinishUsage{Tokens: int(entry.tokensUsed), Calls: entry.calls},
	}
}

func (p *mlaiRunPool) removeEntryLocked(entry *mlaiRunEntry) *mlaiRunFinish {
	if entry == nil {
		return nil
	}
	list := p.entries[entry.key]
	kept := list[:0]
	for _, candidate := range list {
		if candidate != entry {
			kept = append(kept, candidate)
		}
	}
	if len(kept) == 0 {
		delete(p.entries, entry.key)
	} else {
		p.entries[entry.key] = kept
	}
	return p.detachLocked(entry, false)
}

func (p *mlaiRunPool) pickLocked(key mlaiRunKey, now time.Time) *mlaiRunEntry {
	for _, entry := range p.entries[key] {
		if entry.closed || entry.inflight >= mlaiRunMaxInflight || !entry.reusable(now) {
			continue
		}
		if entry.requests+entry.inflight >= mlaiRunMaxRequests {
			continue
		}
		return entry
	}
	return nil
}

func (p *mlaiRunPool) retireStaleForKeyLocked(key mlaiRunKey, now time.Time) []*mlaiRunFinish {
	list := p.entries[key]
	if len(list) == 0 {
		return nil
	}
	kept := list[:0]
	var finishes []*mlaiRunFinish
	for _, entry := range list {
		if entry.inflight == 0 && (entry.closed || !entry.reusable(now)) {
			if finish := p.detachLocked(entry, false); finish != nil {
				finishes = append(finishes, finish)
			}
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) == 0 {
		delete(p.entries, key)
	} else {
		p.entries[key] = kept
	}
	return finishes
}

func (p *mlaiRunPool) evictExcessLocked() []*mlaiRunFinish {
	total := 0
	for _, list := range p.entries {
		total += len(list)
	}
	var finishes []*mlaiRunFinish
	for total > mlaiRunMaxOpen {
		var oldest *mlaiRunEntry
		for _, list := range p.entries {
			for _, entry := range list {
				if entry.inflight > 0 {
					continue
				}
				if oldest == nil || entry.lastUsed.Before(oldest.lastUsed) || (entry.lastUsed.Equal(oldest.lastUsed) && entry.sequence < oldest.sequence) {
					oldest = entry
				}
			}
		}
		if oldest == nil {
			break
		}
		if finish := p.removeEntryLocked(oldest); finish != nil {
			finishes = append(finishes, finish)
		}
		total--
	}
	return finishes
}

type mlaiRunLease struct {
	pool  *mlaiRunPool
	entry *mlaiRunEntry
	once  sync.Once
}

func (s *OpenAIGatewayService) mlaiRunPoolInstance() *mlaiRunPool {
	s.mlaiRunsOnce.Do(func() {
		s.mlaiRuns = newMLAIRunPool()
	})
	return s.mlaiRuns
}

func (s *OpenAIGatewayService) startMLAIRunSweeper(pool *mlaiRunPool) {
	s.mlaiRunsSweepOnce.Do(func() {
		go s.runMLAIRunSweeper(pool)
	})
}

func (s *OpenAIGatewayService) runMLAIRunSweeper(pool *mlaiRunPool) {
	ticker := time.NewTicker(mlaiRunSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-pool.stopCh:
			return
		case <-ticker.C:
			s.sweepMLAIRuns(pool)
		}
	}
}

func (s *OpenAIGatewayService) sweepMLAIRuns(pool *mlaiRunPool) {
	now := pool.clock()
	pool.mu.Lock()
	var finishes []*mlaiRunFinish
	for key, list := range pool.entries {
		kept := list[:0]
		for _, entry := range list {
			if entry.inflight == 0 && (entry.closed || !entry.reusable(now)) {
				if finish := pool.detachLocked(entry, false); finish != nil {
					finishes = append(finishes, finish)
				}
				continue
			}
			kept = append(kept, entry)
		}
		if len(kept) == 0 {
			delete(pool.entries, key)
		} else {
			pool.entries[key] = kept
		}
	}
	pool.mu.Unlock()
	s.finishMLAIRunsAsync(finishes)
}

func (s *OpenAIGatewayService) mlaiRunKeyFor(account *Account, body []byte) mlaiRunKey {
	requestedModel := ""
	if len(body) > 0 {
		requestedModel = gjson.GetBytes(body, "model").String()
	}
	model := strings.TrimSpace(resolveOpenAIForwardModel(account, requestedModel, ""))
	accountID := int64(0)
	if account != nil {
		accountID = account.ID
	}
	return mlaiRunKey{accountID: accountID, model: model}
}

func (s *OpenAIGatewayService) acquireMLAIRun(ctx context.Context, c *gin.Context, account *Account, body []byte) (*mlaiRunLease, error) {
	pool := s.mlaiRunPoolInstance()
	s.startMLAIRunSweeper(pool)
	key := s.mlaiRunKeyFor(account, body)
	for {
		now := pool.clock()
		pool.mu.Lock()
		if pool.closed {
			pool.mu.Unlock()
			return nil, errMLAIRunPoolClosed
		}
		stale := pool.retireStaleForKeyLocked(key, now)
		if entry := pool.pickLocked(key, now); entry != nil {
			entry.inflight++
			entry.lastUsed = now
			pool.mu.Unlock()
			s.finishMLAIRunsAsync(stale)
			return &mlaiRunLease{pool: pool, entry: entry}, nil
		}
		if start, ok := pool.starting[key]; ok {
			pool.mu.Unlock()
			s.finishMLAIRunsAsync(stale)
			select {
			case <-start.done:
				if start.err != nil {
					return nil, start.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		start := &mlaiRunStart{done: make(chan struct{})}
		pool.starting[key] = start
		pool.mu.Unlock()
		s.finishMLAIRunsAsync(stale)
		startCtx, cancelStart := mlaiRunStartContext(ctx)
		entry, err := s.startPooledMLAIRun(startCtx, pool, key, account, body)
		cancelStart()
		var extra []*mlaiRunFinish
		var closedFinish *mlaiRunFinish
		var lease *mlaiRunLease
		pool.mu.Lock()
		if entry != nil && err == nil {
			if pool.closed {
				closedFinish = pool.detachLocked(entry, true)
			} else {
				now = pool.clock()
				entry.inflight++
				entry.lastUsed = now
				pool.addLocked(entry)
				extra = pool.evictExcessLocked()
				lease = &mlaiRunLease{pool: pool, entry: entry}
			}
		}
		if pool.starting[key] == start {
			delete(pool.starting, key)
		}
		start.err = err
		pool.mu.Unlock()
		close(start.done)
		s.finishMLAIRunsAsync(extra)
		if closedFinish != nil {
			go s.sendMLAIRunFinish(closedFinish)
			return nil, errMLAIRunPoolClosed
		}
		if err != nil {
			return nil, err
		}
		return lease, nil
	}
}

func (s *OpenAIGatewayService) acquireFreshMLAIRun(ctx context.Context, c *gin.Context, account *Account, body []byte) (*mlaiRunLease, error) {
	pool := s.mlaiRunPoolInstance()
	s.startMLAIRunSweeper(pool)
	key := s.mlaiRunKeyFor(account, body)
	startCtx, cancelStart := mlaiRunStartContext(ctx)
	entry, err := s.startPooledMLAIRun(startCtx, pool, key, account, body)
	cancelStart()
	if err != nil {
		return nil, err
	}
	pool.mu.Lock()
	if pool.closed {
		finish := pool.detachLocked(entry, true)
		pool.mu.Unlock()
		if finish != nil {
			s.sendMLAIRunFinish(finish)
		}
		return nil, errMLAIRunPoolClosed
	}
	now := pool.clock()
	entry.inflight++
	entry.lastUsed = now
	pool.addLocked(entry)
	extra := pool.evictExcessLocked()
	pool.mu.Unlock()
	s.finishMLAIRunsAsync(extra)
	return &mlaiRunLease{pool: pool, entry: entry}, nil
}

func mlaiRunStartContext(ctx context.Context) (context.Context, context.CancelFunc) {
	base := ctx
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(base), mlaiRunStartTimeout)
}

func (s *OpenAIGatewayService) startPooledMLAIRun(ctx context.Context, pool *mlaiRunPool, key mlaiRunKey, account *Account, body []byte) (*mlaiRunEntry, error) {
	run, err := s.startMLAIGatewayRun(ctx, account, body)
	if err != nil {
		return nil, err
	}
	if _, urlErr := mlai.ChatCompletionsURL(run.Gateway); urlErr != nil {
		s.finishMLAIRun(account, run, "error", mlai.FinishUsage{})
		return nil, urlErr
	}
	now := pool.clock()
	entry := &mlaiRunEntry{
		key:      key,
		account:  account,
		run:      run,
		lastUsed: now,
	}
	if run.Expires > 0 {
		entry.expiresAt = time.UnixMilli(run.Expires)
	}
	return entry, nil
}

func (s *OpenAIGatewayService) releaseMLAIRun(lease *mlaiRunLease, state string, usage mlai.FinishUsage) {
	if lease == nil || lease.entry == nil || lease.pool == nil {
		return
	}
	lease.once.Do(func() {
		pool := lease.pool
		entry := lease.entry
		now := pool.clock()
		pool.mu.Lock()
		if entry.inflight > 0 {
			entry.inflight--
		}
		entry.requests++
		if usage.Tokens > 0 {
			entry.tokensUsed += int64(usage.Tokens)
		}
		if usage.Calls > 0 {
			entry.calls += usage.Calls
		}
		switch state {
		case "error":
			entry.failed++
		case "stopped":
			entry.stopped++
		}
		if entry.tokensUsed >= mlaiRunTokenBudgetCap || entry.requests >= mlaiRunMaxRequests {
			entry.limited = true
			entry.closed = true
		}
		if entry.lastUsed.Before(now) {
			entry.lastUsed = now
		}
		var finish *mlaiRunFinish
		if entry.inflight == 0 && (entry.closed || !entry.reusable(now)) {
			finish = pool.removeEntryLocked(entry)
		}
		pool.mu.Unlock()
		if finish != nil {
			go s.sendMLAIRunFinish(finish)
		}
	})
}

func (s *OpenAIGatewayService) evictMLAIRunLease(lease *mlaiRunLease, limited bool) {
	if lease == nil || lease.entry == nil || lease.pool == nil {
		return
	}
	pool := lease.pool
	var finish *mlaiRunFinish
	pool.mu.Lock()
	if limited {
		lease.entry.limited = true
	} else {
		lease.entry.rejected = true
	}
	if !lease.entry.closed {
		finish = pool.removeEntryLocked(lease.entry)
	}
	pool.mu.Unlock()
	if finish != nil {
		go s.sendMLAIRunFinish(finish)
	}
	s.releaseMLAIRun(lease, "error", mlai.FinishUsage{})
}

func (s *OpenAIGatewayService) applyMLAIRunLeaseResponse(lease *mlaiRunLease, resp *http.Response) {
	if lease == nil {
		return
	}
	if resp == nil || resp.Body == nil || resp.StatusCode >= http.StatusBadRequest {
		s.releaseMLAIRun(lease, "error", mlai.FinishUsage{})
		return
	}
	resp.Body = newMLAIRunResponseBody(resp.Body, func(state string, usage mlai.FinishUsage) {
		s.releaseMLAIRun(lease, state, usage)
	})
}

func (s *OpenAIGatewayService) mlaiRunRejection(resp *http.Response) string {
	if resp == nil {
		return mlaiRunRejectedNone
	}
	if resp.StatusCode == http.StatusConflict {
		return mlaiRunRejectedError
	}
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusBadRequest {
		return mlaiRunRejectedNone
	}
	if resp.Body == nil {
		return mlaiRunRejectedNone
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	if err != nil {
		return mlaiRunRejectedNone
	}
	parsed := gjson.ParseBytes(raw)
	code := strings.TrimSpace(parsed.Get("code").String())
	if code == "" {
		code = strings.TrimSpace(parsed.Get("error.code").String())
	}
	if code == "" {
		code = strings.TrimSpace(parsed.Get("error.type").String())
	}
	if code == "" {
		code = strings.TrimSpace(parsed.Get("type").String())
	}
	switch {
	case code == mlai.CodeRunTokenInvalid:
		return mlaiRunRejectedError
	case resp.StatusCode == http.StatusBadRequest && mlai.IsRunLimitCode(code):
		return mlaiRunRejectedLimit
	default:
		return mlaiRunRejectedNone
	}
}

func (s *OpenAIGatewayService) mlaiRunRejected(resp *http.Response) bool {
	return s.mlaiRunRejection(resp) != mlaiRunRejectedNone
}

func (s *OpenAIGatewayService) sendMLAIRunFinish(finish *mlaiRunFinish) {
	if s == nil || finish == nil || finish.account == nil || finish.run == nil {
		return
	}
	s.finishMLAIRunWithClient(finish.account, s.mlaiClientFor(finish.account), finish.run, finish.state, finish.usage)
}

func (s *OpenAIGatewayService) finishMLAIRunsAsync(finishes []*mlaiRunFinish) {
	for _, finish := range finishes {
		if finish != nil {
			go s.sendMLAIRunFinish(finish)
		}
	}
}

func (s *OpenAIGatewayService) CloseMLAIRuns() {
	if s == nil {
		return
	}
	pool := s.mlaiRunPoolInstance()
	pool.stopOnce.Do(func() {
		close(pool.stopCh)
	})
	pool.mu.Lock()
	pool.closed = true
	var finishes []*mlaiRunFinish
	for key, list := range pool.entries {
		for _, entry := range list {
			entry.closed = true
			if entry.inflight > 0 {
				entry.interrupted = true
			}
			if entry.finished {
				continue
			}
			entry.finished = true
			finishes = append(finishes, &mlaiRunFinish{
				account: entry.account,
				run:     entry.run,
				state:   entry.finishState(),
				usage:   mlai.FinishUsage{Tokens: int(entry.tokensUsed), Calls: entry.calls},
			})
		}
		delete(pool.entries, key)
	}
	pool.mu.Unlock()
	if len(finishes) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, finish := range finishes {
		wg.Add(1)
		go func(finish *mlaiRunFinish) {
			defer wg.Done()
			s.sendMLAIRunFinish(finish)
		}(finish)
	}
	wg.Wait()
}
