package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

const (
	modelRegistryFile          = "model_registry.json"
	modelRegistryCheckInterval = 10 * time.Minute
	modelRegistrySearchLimit   = 30
)

const (
	registryNameCanonical = iota
	registryNameByMaker
	registryNameByProvider
	registryNameByOwner
	registryNameSources
)

// ModelCapabilities describes what a model accepts; nil modalities and an unset EffortKnown mean the source does not say.
type ModelCapabilities struct {
	RegistryID   string   `json:"id"`
	Name         string   `json:"name"`
	EffortKnown  bool     `json:"effort_known"`
	EffortLevels []string `json:"effort_levels"`
	Image        *bool    `json:"image"`
	Video        *bool    `json:"video"`
}

// ModelRegistry keeps a local copy of the public models.dev catalog.
type ModelRegistry struct {
	remote   PricingRemoteClient
	path     string
	snapshot atomic.Pointer[modelRegistrySnapshot]
	cancel   context.CancelFunc
	done     chan struct{}
}

type modelRegistryEntry struct {
	providerID string
	id         string
	model      modelsDevModel
}

type modelRegistrySnapshot struct {
	updatedAt time.Time
	providers map[string]modelsDevProvider
	entries   map[string]modelRegistryEntry
	canonical map[string]ModelCapabilities
	names     [registryNameSources]map[string]string
	baseURLs  sync.Map
}

func NewModelRegistry(remote PricingRemoteClient, dataDir string) *ModelRegistry {
	return &ModelRegistry{remote: remote, path: filepath.Join(dataDir, modelRegistryFile)}
}

func ProvideModelRegistry(cfg *config.Config, remote PricingRemoteClient) *ModelRegistry {
	registry := NewModelRegistry(remote, cfg.Pricing.DataDir)
	SetCodexModelRegistry(registry)
	registry.Start()
	return registry
}

// Start loads the saved copy and keeps it fresh in the background.
func (r *ModelRegistry) Start() {
	if err := r.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("saved model registry is unusable", "error", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(modelRegistryCheckInterval)
		defer ticker.Stop()
		for {
			if current := r.snapshot.Load(); current == nil || time.Since(current.updatedAt) >= modelsDevRegistryTTL {
				if err := r.Refresh(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("model registry refresh failed, keeping the last copy", "error", err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (r *ModelRegistry) Stop() {
	if r == nil || r.cancel == nil {
		return
	}
	r.cancel()
	<-r.done
}

func (r *ModelRegistry) load() error {
	info, err := os.Stat(r.path)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(r.path)
	if err != nil {
		return err
	}
	snapshot, err := parseModelRegistry(body, info.ModTime())
	if err != nil {
		return err
	}
	r.snapshot.Store(snapshot)
	return nil
}

func (r *ModelRegistry) Refresh(ctx context.Context) error {
	body, err := r.remote.FetchPricingJSON(ctx, modelsDevRegistryURL)
	if err != nil {
		return fmt.Errorf("download model registry: %w", err)
	}
	snapshot, err := parseModelRegistry(body, time.Now())
	if err != nil {
		return err
	}
	r.snapshot.Store(snapshot)
	if err := writeModelRegistryFile(r.path, body); err != nil {
		slog.Warn("model registry could not be saved", "error", err)
	}
	return nil
}

func writeModelRegistryFile(path string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), modelRegistryFile+".*")
	if err != nil {
		return err
	}
	_, err = file.Write(body)
	if err = errors.Join(err, file.Close()); err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

func parseModelRegistry(body []byte, updatedAt time.Time) (*modelRegistrySnapshot, error) {
	var providers map[string]modelsDevProvider
	if err := json.Unmarshal(body, &providers); err != nil {
		return nil, fmt.Errorf("parse model registry: %w", err)
	}
	if len(providers) == 0 {
		return nil, errors.New("model registry is empty")
	}
	snapshot := &modelRegistrySnapshot{
		updatedAt: updatedAt,
		providers: providers,
		entries:   make(map[string]modelRegistryEntry),
		canonical: make(map[string]ModelCapabilities),
		names:     [registryNameSources]map[string]string{{}, {}, {}, {}},
	}
	shared := make(map[string][]modelRegistryEntry)
	for providerID, provider := range providers {
		provider.ID = providerID
		providers[providerID] = provider
		for modelID, model := range provider.Models {
			entry := modelRegistryEntry{providerID: providerID, id: providerID + "/" + modelID, model: model}
			snapshot.entries[strings.ToLower(entry.id)] = entry
			if canonicalID := strings.ToLower(model.CanonicalModelID); canonicalID != "" {
				shared[canonicalID] = append(shared[canonicalID], entry)
				claimRegistryName(snapshot.names[registryNameByProvider], modelID, canonicalID)
				if strings.HasPrefix(canonicalID, providerID+"/") {
					claimRegistryName(snapshot.names[registryNameByMaker], modelID, canonicalID)
				}
			}
		}
	}
	makers := make(map[string]bool)
	for canonicalID := range shared {
		maker, _, _ := strings.Cut(canonicalID, "/")
		makers[maker] = true
	}
	for id, entry := range snapshot.entries {
		if _, listed := shared[id]; !listed && entry.model.CanonicalModelID == "" && makers[entry.providerID] {
			snapshot.canonical[id] = mergeRegistryEntries(id, []modelRegistryEntry{entry})
			claimRegistryName(snapshot.names[registryNameByOwner], bareModelName(id), id)
		}
	}
	for canonicalID, entries := range shared {
		if own, ok := snapshot.entries[canonicalID]; ok {
			entries = []modelRegistryEntry{own}
		}
		snapshot.canonical[canonicalID] = mergeRegistryEntries(canonicalID, entries)
		claimRegistryName(snapshot.names[registryNameCanonical], bareModelName(canonicalID), canonicalID)
	}
	return snapshot, nil
}

func claimRegistryName(names map[string]string, name, canonicalID string) {
	name = registryNameKey(name)
	if current, taken := names[name]; taken && current != canonicalID {
		canonicalID = ""
	}
	names[name] = canonicalID
}

var registryNameSeparators = strings.NewReplacer(".", "-", "_", "-")

func registryNameKey(name string) string {
	return registryNameSeparators.Replace(strings.ToLower(name))
}

func bareModelName(model string) string {
	return model[strings.LastIndexByte(model, '/')+1:]
}

// mergeRegistryEntries trusts the maker's own entry and otherwise keeps only what most providers agree on.
func mergeRegistryEntries(canonicalID string, entries []modelRegistryEntry) ModelCapabilities {
	slices.SortFunc(entries, func(a, b modelRegistryEntry) int { return strings.Compare(a.id, b.id) })
	maker, _, _ := strings.Cut(canonicalID, "/")
	if own := slices.DeleteFunc(slices.Clone(entries), func(entry modelRegistryEntry) bool { return entry.providerID != maker }); len(own) > 0 {
		entries = own
	}
	merged := ModelCapabilities{RegistryID: canonicalID, EffortLevels: []string{}}
	levelVotes := make(map[string]int)
	var declared, withoutLevels, withInput, image, video int
	for _, entry := range entries {
		capabilities := entry.capabilities()
		merged.Name = cmp.Or(merged.Name, capabilities.Name)
		if capabilities.EffortKnown {
			declared++
			withoutLevels += boolCount(len(capabilities.EffortLevels) == 0)
		}
		for _, level := range capabilities.EffortLevels {
			levelVotes[level]++
		}
		if capabilities.Image != nil {
			withInput++
			image += boolCount(*capabilities.Image)
			video += boolCount(*capabilities.Video)
		}
	}
	for _, level := range comboEffortLadder {
		if declared > 0 && mostRegistryEntries(levelVotes[level], declared) {
			merged.EffortLevels = append(merged.EffortLevels, level)
		}
	}
	merged.EffortKnown = len(merged.EffortLevels) > 0 || declared > 0 && mostRegistryEntries(withoutLevels, declared)
	merged.Image = agreedRegistryModality(image, withInput)
	merged.Video = agreedRegistryModality(video, withInput)
	return merged
}

func mostRegistryEntries(votes, total int) bool {
	return votes*5 >= total*4
}

func agreedRegistryModality(votes, total int) *bool {
	supported := mostRegistryEntries(votes, total)
	if total == 0 || !supported && !mostRegistryEntries(total-votes, total) {
		return nil
	}
	return &supported
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (e modelRegistryEntry) capabilities() ModelCapabilities {
	capabilities := ModelCapabilities{
		RegistryID:   e.id,
		Name:         e.model.Name,
		EffortKnown:  e.model.ReasoningOptions != nil || e.model.Reasoning != nil && !*e.model.Reasoning,
		EffortLevels: orderedEffortLevels(reasoningLevelsFromModelsDevOptions(e.model.ReasoningOptions)),
	}
	if input := e.model.Modalities.Input; len(input) > 0 {
		image, video := slices.Contains(input, ComboMediaImage), slices.Contains(input, ComboMediaVideo)
		capabilities.Image, capabilities.Video = &image, &video
	}
	return capabilities
}

func (c ModelCapabilities) withDefaults(fallback ModelCapabilities) ModelCapabilities {
	c.RegistryID = cmp.Or(c.RegistryID, fallback.RegistryID)
	c.Name = cmp.Or(c.Name, fallback.Name)
	if !c.EffortKnown {
		c.EffortKnown, c.EffortLevels = fallback.EffortKnown, fallback.EffortLevels
	}
	c.Image = cmp.Or(c.Image, fallback.Image)
	c.Video = cmp.Or(c.Video, fallback.Video)
	return c
}

func orderedEffortLevels(levels []string) []string {
	ordered := make([]string, 0, len(levels))
	for _, level := range comboEffortLadder {
		if slices.ContainsFunc(levels, func(candidate string) bool { return NormalizeComboEffort(candidate) == level }) {
			ordered = append(ordered, level)
		}
	}
	return ordered
}

// canonicalID follows the spellings the gateway already treats as one model; a name shared by several models matches nothing.
func (s *modelRegistrySnapshot) canonicalID(model string) string {
	for _, spelling := range []string{
		model, claude.CanonicalModelID(model), normalizeKnownOpenAICodexModel(model),
		strings.ToLower(xai.ResolveGrokTextResponsesModelID(model)), kimiK31APIModelID(model),
		strings.Replace(model, "deepseek-4", "deepseek-v4", 1),
		normalizeKnownOpenAICodexModel(withoutGPTEffortSuffix(model)),
	} {
		if _, ok := s.canonical[spelling]; ok {
			return spelling
		}
		for _, name := range []string{spelling, bareModelName(spelling)} {
			for _, names := range s.names {
				if canonicalID, ok := names[registryNameKey(name)]; ok {
					return canonicalID
				}
			}
		}
	}
	return ""
}

func withoutGPTEffortSuffix(model string) string {
	end := strings.LastIndexByte(model, '-')
	if end > 0 && strings.HasPrefix(bareModelName(model), "gpt-") && isOpenAIGPT6EffortSuffix(model[end+1:]) {
		return model[:end]
	}
	return model
}

func (s *modelRegistrySnapshot) providerID(account *Account) string {
	baseURL := upstreamModelRegistryBaseURL(account)
	if baseURL == "" {
		return ""
	}
	if cached, ok := s.baseURLs.Load(baseURL); ok {
		id, _ := cached.(string)
		return id
	}
	provider, _ := matchModelsDevProvider(s.providers, baseURL)
	s.baseURLs.Store(baseURL, provider.ID)
	return provider.ID
}

func (r *ModelRegistry) current() *modelRegistrySnapshot {
	if r == nil {
		return nil
	}
	return r.snapshot.Load()
}

// Resolve matches an upstream model by the account's provider first and by its canonical model second.
func (r *ModelRegistry) Resolve(account *Account, model string) ModelCapabilities {
	snapshot := r.current()
	model = normalizeClaudeCodeLongContextModel(strings.ToLower(strings.TrimSpace(model)))
	if snapshot == nil || model == "" {
		return ModelCapabilities{}
	}
	var capabilities ModelCapabilities
	canonicalID := ""
	if entry, ok := snapshot.entries[snapshot.providerID(account)+"/"+model]; ok {
		capabilities = entry.capabilities()
		canonicalID = strings.ToLower(entry.model.CanonicalModelID)
	}
	return capabilities.withDefaults(snapshot.canonical[cmp.Or(canonicalID, snapshot.canonicalID(model))])
}

// Lookup returns the registry model an administrator picked by ID.
func (r *ModelRegistry) Lookup(id string) (ModelCapabilities, bool) {
	snapshot := r.current()
	id = strings.ToLower(strings.TrimSpace(id))
	if snapshot == nil || id == "" {
		return ModelCapabilities{}, false
	}
	if capabilities, ok := snapshot.canonical[id]; ok {
		return capabilities, true
	}
	entry, ok := snapshot.entries[id]
	if !ok {
		return ModelCapabilities{}, false
	}
	return entry.capabilities().withDefaults(snapshot.canonical[strings.ToLower(entry.model.CanonicalModelID)]), true
}

type ModelRegistrySearchResult struct {
	UpdatedAt *time.Time          `json:"updated_at"`
	Models    []ModelCapabilities `json:"models"`
}

// Search finds registry models whose ID or name contains every word of the query, shared models before provider copies.
func (r *ModelRegistry) Search(query string) ModelRegistrySearchResult {
	result := ModelRegistrySearchResult{Models: []ModelCapabilities{}}
	snapshot := r.current()
	if snapshot == nil {
		return result
	}
	result.UpdatedAt = &snapshot.updatedAt
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return result
	}
	matches := func(id, name string) bool {
		text := id + " " + strings.ToLower(name)
		return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
	}
	shortestFirst := func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) }
	var shared, copies []string
	for id, capabilities := range snapshot.canonical {
		if matches(id, capabilities.Name) {
			shared = append(shared, id)
		}
	}
	for id, entry := range snapshot.entries {
		if _, listed := snapshot.canonical[id]; !listed && matches(id, entry.model.Name) {
			copies = append(copies, id)
		}
	}
	slices.SortFunc(shared, shortestFirst)
	slices.SortFunc(copies, shortestFirst)
	for _, id := range slices.Concat(shared, copies) {
		if len(result.Models) == modelRegistrySearchLimit {
			break
		}
		capabilities, _ := r.Lookup(id)
		result.Models = append(result.Models, capabilities)
	}
	return result
}
