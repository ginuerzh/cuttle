package gateway

import (
	"context"
	"sync"
	"time"

	"github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/safeguards"
	"github.com/ginuerzh/cuttle/internal/stats"
)

// One policy is shared by all nodes and variants of a route. Only gateway
// authentication can supply a caller ID. Anonymous requests share one bucket.
type reviewPolicy struct {
	next         safeguards.Classifier
	allowed      map[string]bool
	limit, daily int
	now          func() time.Time
	mu           sync.Mutex
	minute, day  int64
	tokens       map[string]int
	used         map[string]int
}

func newReviewPolicy(next safeguards.Classifier, cfg config.Safeguards) *reviewPolicy {
	p := &reviewPolicy{next: next, allowed: map[string]bool{}, limit: cfg.RequestsPerMinute, daily: cfg.DailyTokenBudget, now: time.Now}
	for _, id := range cfg.AllowedGatewayKeys {
		p.allowed[id] = true
	}
	return p
}

func (p *reviewPolicy) allow(id string, cost int) bool {
	if len(p.allowed) > 0 && (id == "" || !p.allowed[id]) {
		return false
	}
	if p.limit == 0 && p.daily == 0 {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now().Unix()
	if day := now / 86400; p.tokens == nil || day != p.day {
		p.day = day
		p.tokens = map[string]int{}
	}
	if m := now / 60; p.used == nil || m != p.minute {
		p.minute = m
		p.used = make(map[string]int)
	}
	if (p.limit > 0 && p.used[id] >= p.limit) || (p.daily > 0 && cost > p.daily-p.tokens[id]) {
		return false
	}
	p.used[id]++
	p.tokens[id] += cost
	return true
}

func (p *reviewPolicy) Evaluate(ctx context.Context, rc *safeguards.ReviewContext) map[string]safeguards.Verdict {
	cost := 0
	if p.daily > 0 {
		var err error
		cost, err = safeguards.EstimatedReviewTokens(rc)
		if err != nil {
			return nil
		}
	}
	if !p.allow(stats.GatewayKeyIDFromContext(ctx), cost) {
		return nil
	}
	return p.next.Evaluate(ctx, rc)
}
