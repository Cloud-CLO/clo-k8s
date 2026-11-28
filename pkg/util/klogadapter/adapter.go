package klogadapter

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"k8s.io/klog/v2"
)

type KlogHandler struct {
	attrs []slog.Attr
	group string
}

func New() *KlogHandler {
	return &KlogHandler{}
}

func (h *KlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	// Klog mapping:
	// Error -> Error
	// Warn -> Warning
	// Info -> Info
	// Debug -> V(4) (arbitrary choice, standard for debug)

	if level >= slog.LevelError {
		return true // Always log errors
	}
	if level >= slog.LevelWarn {
		return true // Always log warnings
	}
	if level >= slog.LevelInfo {
		return klog.V(0).Enabled()
	}
	return klog.V(4).Enabled()
}

func (h *KlogHandler) Handle(ctx context.Context, r slog.Record) error {
	var sb strings.Builder
	sb.WriteString(r.Message)

	// slog.Record.Time is included if it's not zero.
	// klog will add its own timestamp, but we preserve the original event time if provided.
	if !r.Time.IsZero() {
		sb.WriteString(fmt.Sprintf(" (time=%s)", r.Time.Format(time.RFC3339)))
	}

	// Collect attributes
	if r.NumAttrs() > 0 || len(h.attrs) > 0 {
		sb.WriteString(" [")

		// Helper to format attrs
		formatAttr := func(a slog.Attr) {
			sb.WriteString(fmt.Sprintf("%s=%v ", a.Key, a.Value.Any()))
		}

		for _, a := range h.attrs {
			formatAttr(a)
		}
		r.Attrs(func(a slog.Attr) bool {
			formatAttr(a)
			return true
		})

		sb.WriteString("]")
	}

	fullMsg := sb.String()

	// klog.*Depth(1, ...) is used to skip this Handle method in the stack trace.
	// slog.Record.PC contains the program counter at the log site,
	// but klog doesn't support direct PC injection.
	if r.Level >= slog.LevelError {
		klog.ErrorDepth(1, fullMsg)
	} else if r.Level >= slog.LevelWarn {
		klog.WarningDepth(1, fullMsg)
	} else if r.Level >= slog.LevelInfo {
		klog.InfoDepth(1, fullMsg)
	} else {
		// Debug
		klog.V(4).InfoDepth(1, fullMsg)
	}

	return nil
}

func (h *KlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	newAttrs := make([]slog.Attr, len(h.attrs)+len(attrs))
	copy(newAttrs, h.attrs)
	copy(newAttrs[len(h.attrs):], attrs)
	return &KlogHandler{attrs: newAttrs, group: h.group}
}

func (h *KlogHandler) WithGroup(name string) slog.Handler {
	// Simple group support: prepend name to keys?
	// For simplicity, just append to group string or ignore.
	// Implementing proper group support requires managing state better.
	// For klog (unstructured), maybe just prefix?
	newGroup := h.group
	if newGroup != "" {
		newGroup += "." + name
	} else {
		newGroup = name
	}
	return &KlogHandler{attrs: h.attrs, group: newGroup}
}
