package app

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"mayoi/internal/openidea"
)

type completionDocumentationSelection struct {
	item       editor.Completion
	source     *openidea.CompletionItem
	generation uint64
	version    uint64
	cursor     int
	index      int
}

type completionDocumentationRequest struct {
	selection completionDocumentationSelection
	cancel    context.CancelFunc
}

func (m *Model) stopCompletionDocumentation(t *Tab) {
	if t == nil {
		return
	}
	if request := t.completion.documentation; request != nil {
		request.cancel()
		t.completion.documentation = nil
	}
	if m.documentation.automatic && m.documentation.tab == t {
		m.closeDocumentationPopup()
	}
}

func completionDocumentationSelectionFor(t *Tab, item editor.Completion, info completionInfo) completionDocumentationSelection {
	return completionDocumentationSelection{
		item: item, source: info.LSP,
		generation: t.completion.generation, version: t.completion.version,
		cursor: t.completion.cursor, index: t.completion.selectedIndex,
	}
}

func (m *Model) automaticCompletionDocumentationEnabled() bool {
	return m.completionShowDocumentation() && !m.PowerSaveMode() &&
		(m.documentation.popup == nil || m.documentation.automatic)
}

func (m *Model) scheduleCompletionDocumentation(t *Tab) {
	item, info, selected := m.selectedCompletion(t)
	if !selected || m.ctx == nil || !m.automaticCompletionDocumentationEnabled() {
		m.stopCompletionDocumentation(t)
		return
	}
	selection := completionDocumentationSelectionFor(t, item, info)
	if request := t.completion.documentation; request != nil && request.selection == selection {
		return
	}
	m.stopCompletionDocumentation(t)

	hasDoc := hasCompletionDocumentation(item, info.LSP)
	resolve := false
	hasSignature := false
	if info.LSP != nil {
		data := strings.TrimSpace(string(info.LSP.Data))
		resolve = info.LSP.Server != 0 && t.doc.ID() != 0 &&
			(m.mgr != nil || m.invokeHook != nil) && (!hasDoc || data != "" && data != "null")
		hasSignature = strings.TrimSpace(item.Detail) != "" ||
			info.LSP.Detail != nil && strings.TrimSpace(*info.LSP.Detail) != ""
	}
	if !hasDoc && !hasSignature && !resolve {
		return
	}

	parent := m.ctx
	ctx, cancel := context.WithCancel(parent)
	request := &completionDocumentationRequest{selection: selection, cancel: cancel}
	t.completion.documentation = request
	docID, language, root := t.doc.ID(), t.doc.Info().Language, m.Root()
	readyAt := time.Now().Add(m.completionDocumentationDelay())
	go func() {
		defer cancel()
		var entry documentationEntry
		if resolve {
			resolveCtx, stop := context.WithTimeout(ctx, lspTimeout)
			entry, _ = m.resolveCompletionDocumentation(resolveCtx, docID, item, *info.LSP, language)
			stop()
		} else {
			entry.blocks = completionDocumentationBlocks(item, info.LSP, language)
		}
		if len(entry.blocks) == 0 {
			return
		}
		// Resolve and the display delay run in parallel. Loading from the
		// language server never shows an empty automatic popup.
		delay := time.NewTimer(time.Until(readyAt))
		defer delay.Stop()
		select {
		case <-ctx.Done():
			return
		case <-delay.C:
		}
		if ctx.Err() != nil {
			return
		}
		m.post(func() {
			current, currentInfo, ok := m.selectedCompletion(t)
			if parent.Err() != nil || !ok || m.tab() != t || m.Root() != root ||
				t.completion.documentation != request || !m.automaticCompletionDocumentationEnabled() ||
				completionDocumentationSelectionFor(t, current, currentInfo) != selection {
				return
			}
			view := &documentationView{}
			view.push(entry)
			d := &m.documentation
			d.popup, d.tab, d.offset, d.version = view, t, selection.cursor, selection.version
			d.automatic = true
			m.invalidate()
		})
	}()
}
