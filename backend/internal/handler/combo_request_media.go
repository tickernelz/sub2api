package handler

import (
	"bytes"
	"encoding/json"
	"strings"
)

type comboRequestMedia struct {
	HasImage bool
	HasVideo bool
}

var (
	comboImagePartTypes = map[string]struct{}{
		"image":       {},
		"image_url":   {},
		"input_image": {},
	}
	comboVideoPartTypes = map[string]struct{}{
		"video":                 {},
		"video_url":             {},
		"input_video":           {},
		"input_video_reference": {},
		"video_read":            {},
	}
)

func detectComboRequestMedia(body []byte) comboRequestMedia {
	var media comboRequestMedia
	if len(body) == 0 {
		return media
	}
	if !containsComboMediaMarker(body) {
		return media
	}
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return media
	}
	object, ok := root.(map[string]any)
	if !ok {
		return media
	}
	for _, key := range []string{"messages", "input", "system", "tools"} {
		value, exists := object[key]
		if !exists {
			continue
		}
		collectComboMediaFromValue(value, &media)
		if media.HasImage && media.HasVideo {
			break
		}
	}
	return media
}

func containsComboMediaMarker(body []byte) bool {
	return bytes.Contains(body, []byte("image")) || bytes.Contains(body, []byte("video"))
}

func collectComboMediaFromValue(value any, media *comboRequestMedia) {
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			collectComboMediaFromValue(item, media)
		}
	case map[string]any:
		if kind, ok := typed["type"].(string); ok {
			normalized := strings.ToLower(strings.TrimSpace(kind))
			if _, isImage := comboImagePartTypes[normalized]; isImage {
				media.HasImage = true
			}
			if _, isVideo := comboVideoPartTypes[normalized]; isVideo {
				media.HasVideo = true
			}
		}
		for _, key := range []string{"content", "parts", "items", "input", "messages", "tools"} {
			child, exists := typed[key]
			if !exists {
				continue
			}
			collectComboMediaFromValue(child, media)
		}
	}
}
