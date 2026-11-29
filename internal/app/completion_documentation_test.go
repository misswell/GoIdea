package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mayoi/internal/openidea"
)

func TestCompletionDocumentationLookupHonorsSettings(t *testing.T) {
	for _, tc := range []struct {
		name string
		auto bool
	}{
		{name: "automatic disabled"},
		{name: "automatic enabled", auto: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const delay = 100 * time.Millisecond
			m, tab, tester, posts := completionDocumentationLookupTest(t, tc.auto, delay)
			m.invokeHook = func(context.Context, string, any) (json.RawMessage, error) {
				t.Error("inline documentation made an RPC")
				return nil, context.Canceled
			}
			item := editor.Completion{Label: "sum", Documentation: "Returns the sum."}
			started := time.Now()
			m.showTrackedCompletions(tab, editor.CompletionRequest{}, 0, []editor.Completion{item}, nil)
			tester.Frame()
			if !tester.HasText(item.Label) || tester.HasText(item.Documentation) || m.documentation.popup != nil {
				t.Fatalf("lookup immediately rendered %q", tester.Texts())
			}
			if tc.auto {
				runDocumentationPost(t, posts)
				if time.Since(started) < delay {
					t.Fatal("documentation appeared before the configured delay")
				}
			} else {
				if tab.completion.documentation != nil {
					t.Fatal("automatic documentation was scheduled with the setting disabled")
				}
				m.QuickDocumentation()
			}
			tester.Frame()
			if m.documentation.popup == nil || m.documentation.automatic != tc.auto ||
				!tester.HasText(item.Documentation) {
				t.Fatalf("documentation missing from the popup: %q", tester.Texts())
			}
			if tc.auto {
				tester.Key(0, ui.KeyEscape)
				tester.Frame()
				if m.documentation.popup != nil || tester.HasText(item.Label) || tester.HasText(item.Documentation) {
					t.Fatalf("Escape left the lookup or documentation visible: %q", tester.Texts())
				}
			}
		})
	}
}

func TestCompletionDocumentationLookupResolvesCurrentSelection(t *testing.T) {
	m, tab, tester, posts := completionDocumentationLookupTest(t, true, 0)
	type resolveCall struct {
		label string
		ctx   context.Context
		reply chan string
	}
	calls := make(chan resolveCall, 3)
	m.invokeHook = func(ctx context.Context, command string, args any) (json.RawMessage, error) {
		if command != "lsp_resolve_completion" {
			t.Errorf("command = %q, want lsp_resolve_completion", command)
		}
		item := args.(map[string]any)["item"].(openidea.CompletionItem)
		reply := make(chan string, 1)
		calls <- resolveCall{item.Label, ctx, reply}
		select {
		case <-m.ctx.Done():
			return nil, m.ctx.Err()
		case value := <-reply:
			item.Documentation = &openidea.Markup{Kind: "markdown", Value: value}
			return json.Marshal(item)
		}
	}
	nextCall := func(want string) resolveCall {
		t.Helper()
		select {
		case call := <-calls:
			if call.label != want {
				t.Fatalf("resolving %q, want %q", call.label, want)
			}
			return call
		case <-time.After(2 * time.Second):
			t.Fatalf("resolve for %q did not start", want)
			return resolveCall{}
		}
	}
	items, infos := lspCompletionItems([]openidea.CompletionItem{
		{Label: "first", InsertText: "first", Server: 1, Data: json.RawMessage(`{"symbol":"first"}`)},
		{Label: "second", InsertText: "second", Server: 1},
	})
	m.showTrackedCompletions(tab, editor.CompletionRequest{}, 0, items, infos)
	tester.Frame()
	first := nextCall("first")
	if m.documentation.popup != nil {
		t.Fatal("automatic popup appeared before resolving")
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	second := nextCall("second")
	if first.ctx.Err() == nil {
		t.Fatal("changing the selected row did not cancel the previous resolve")
	}
	first.reply <- "Stale documentation."
	second.reply <- "Resolved documentation."
	runDocumentationPost(t, posts)
	tester.Frame()
	if !tester.HasText("Resolved documentation.") || tester.HasText("Stale documentation.") {
		t.Fatalf("lookup documentation = %q", tester.Texts())
	}

	tester.Key(0, ui.KeyUp)
	tester.Frame()
	first = nextCall("first")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if first.ctx.Err() == nil || tab.completion.documentation != nil || m.documentation.popup != nil {
		t.Fatal("closing the lookup did not cancel pending documentation")
	}
}

func completionDocumentationLookupTest(t *testing.T, automatic bool, delay time.Duration) (
	*Model, *Tab, *ui.Tester, <-chan func(),
) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	m := completionSettingsModel(map[string]any{
		"editor.completion.showDocumentation":  automatic,
		"editor.completion.documentationDelay": int(delay.Milliseconds()),
	})
	m.ctx = ctx
	doc := fileActionDocument(t, true)
	tab := &Tab{doc: doc, state: &editor.State{Buffer: doc.Buffer()}}
	tab.state.RenderCompletions = m.renderedCompletion
	tab.state.OnInput = func(ev ui.InputEvent) bool { return m.tabTemplateInput(tab, ev) }
	m.tabs = []*Tab{tab}
	posts := make(chan func(), 4)
	m.postHook = func(fn func()) { posts <- fn }
	firstFrame := true
	tester := ui.NewTester(func(c *ui.Context) {
		view := editor.View(c, tab.state).Fill()
		if firstFrame {
			view.Focus()
			firstFrame = false
		}
		m.positionDocumentation(tab, view)
		if m.documentation.popup != nil {
			m.documentationPopup(c, c.Theme())
		}
	}, 1200, 600)
	tester.Frame()
	tester.Frame()
	return m, tab, tester, posts
}

func runDocumentationPost(t *testing.T, posts <-chan func()) {
	t.Helper()
	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("lookup documentation did not arrive")
	}
}
