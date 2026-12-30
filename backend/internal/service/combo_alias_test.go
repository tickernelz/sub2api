package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type aliasIndexRepo struct {
	ComboRepository
	load func() ([]string, error)
}

func (r *aliasIndexRepo) ListReservedAliases(context.Context) ([]string, error) { return r.load() }

func TestComboAliasIndexServesKnownAliasesWhileRefreshing(t *testing.T) {
	index := &comboAliasIndex{}
	now := time.Now()
	require.Contains(t, index.load(context.Background(), &aliasIndexRepo{load: func() ([]string, error) { return []string{"Known"}, nil }}, now), "known")

	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	slow := &aliasIndexRepo{load: func() ([]string, error) {
		close(started)
		<-release
		return nil, errors.New("database unavailable")
	}}
	later := now.Add(comboAliasIndexTTL)
	go func() {
		defer close(done)
		index.load(context.Background(), slow, later)
	}()
	<-started
	require.Contains(t, index.load(context.Background(), slow, later), "known")
	close(release)
	<-done
	require.Contains(t, index.load(context.Background(), slow, later), "known")
}

func TestComboAliasIndexReloadsAfterAnEditDuringRefresh(t *testing.T) {
	index := &comboAliasIndex{}
	now := time.Now()
	index.load(context.Background(), &aliasIndexRepo{load: func() ([]string, error) {
		index.invalidate()
		return []string{"before-edit"}, nil
	}}, now)

	aliases := index.load(context.Background(), &aliasIndexRepo{load: func() ([]string, error) { return []string{"after-edit"}, nil }}, now)
	require.Contains(t, aliases, "after-edit")
}
