package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// errBrokerUnavailableForClear indicates the user attempted local DB cleanup while running in
// read-only mode without an active SafetyBroker IPC connection.
var errBrokerUnavailableForClear = errors.New("ui: broker read client unavailable for data cleanup")

const (
	dataClearScopeSessionHistory = "session_history"
	dataClearScopeSharedMemory   = "shared_memory"
	dataClearScopeLogs           = "logs"
)

type dataClearRowSpec struct {
	scope    string
	titleKey string
	descKey  string
}

var dataClearRows = []dataClearRowSpec{
	{scope: dataClearScopeSessionHistory, titleKey: "data_clear_history_title", descKey: "data_clear_history_desc"},
	{scope: dataClearScopeSharedMemory, titleKey: "data_clear_memory_title", descKey: "data_clear_memory_desc"},
	{scope: dataClearScopeLogs, titleKey: "data_clear_logs_title", descKey: "data_clear_logs_desc"},
}

// DataClearCardState holds reactive UI signals for the lightweight inline-confirmed
// "Local Data & Privacy Cleanup" card inside the Safety & Permissions tab.
type DataClearCardState struct {
	PendingScope *ui.Signal[string]
	BusyScope    *ui.Signal[string]
	StatusByKey  map[string]*ui.Signal[string]
	ErrorByKey   map[string]*ui.Signal[bool]

	// Optional test/runtime hooks injected by SettingsState.
	OnClearDataScope            func(ctx context.Context, scope string, userConfirmed bool) (int64, error)
	OnPruneCompletedCheckpoints func(ctx context.Context) error
}

// NewDataClearCardState initializes isolated signals for the 3 allowlisted cleanup rows.
func NewDataClearCardState() *DataClearCardState {
	statusMap := make(map[string]*ui.Signal[string], len(dataClearRows))
	errMap := make(map[string]*ui.Signal[bool], len(dataClearRows))
	for _, row := range dataClearRows {
		statusMap[row.scope] = ui.NewSignal("")
		errMap[row.scope] = ui.NewSignal(false)
	}
	return &DataClearCardState{
		PendingScope: ui.NewSignal(""),
		BusyScope:    ui.NewSignal(""),
		StatusByKey:  statusMap,
		ErrorByKey:   errMap,
	}
}

// ResetConfirmation disarms any pending two-step inline confirmation without interrupting an in-flight clear.
func (st *DataClearCardState) ResetConfirmation() {
	if st == nil || st.PendingScope == nil {
		return
	}
	st.PendingScope.Set("")
}

func (st *DataClearCardState) setRowStatus(scope, msg string, isErr bool) {
	if st == nil {
		return
	}
	if sig := st.StatusByKey[scope]; sig != nil {
		sig.Set(msg)
	}
	if sig := st.ErrorByKey[scope]; sig != nil {
		sig.Set(isErr)
	}
}

func formatDataClearError(lang Language, err error) string {
	if errors.Is(err, errBrokerUnavailableForClear) {
		return v092Label(lang, "data_clear_broker_offline")
	}
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		msg = "error"
	}
	return fmt.Sprintf(v092Label(lang, "data_clear_failed_fmt"), msg)
}

// HandleRowClick advances the inline two-step confirmation flow for scope:
//   - First click sets PendingScope=scope (no destructive IPC call, no modal popup).
//   - Second click on the same armed scope executes OnClearDataScope(ctx, scope, true).
//   - For session_history, calls OnPruneCompletedCheckpoints(ctx) after a successful clear if wired.
func (st *DataClearCardState) HandleRowClick(scope string, lang Language, post func(func()), clearFn func(context.Context, string, bool) (int64, error), pruneFn func(context.Context) error) {
	st.handleRowClickWithLangFn(scope, func() Language { return lang }, post, clearFn, pruneFn)
}

func (st *DataClearCardState) handleRowClickWithLangFn(scope string, langFn func() Language, post func(func()), clearFn func(context.Context, string, bool) (int64, error), pruneFn func(context.Context) error) {
	if st == nil || st.BusyScope == nil || st.PendingScope == nil {
		return
	}
	resolveLang := func() Language {
		if langFn != nil {
			return langFn()
		}
		return LangEN
	}
	if st.BusyScope.Get() != "" {
		return
	}
	if st.PendingScope.Get() != scope {
		st.PendingScope.Set(scope)
		st.setRowStatus(scope, "", false)
		return
	}
	st.PendingScope.Set("")
	curLang := resolveLang()
	if clearFn == nil {
		st.setRowStatus(scope, v092Label(curLang, "data_clear_broker_offline"), true)
		return
	}
	st.BusyScope.Set(scope)
	st.setRowStatus(scope, v092Label(curLang, "data_clear_working"), false)
	dispatch := func(fn func()) {
		if post != nil {
			post(fn)
			return
		}
		fn()
	}
	go func(targetScope string) {
		reqCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		deleted, err := clearFn(reqCtx, targetScope, true)
		var pruneErr error
		if err == nil && targetScope == dataClearScopeSessionHistory && pruneFn != nil {
			// Give completed checkpoint pruning an independent timeout so slow DB cleanup
			// cannot starve disk cleanup and silently leave residual transcripts behind.
			func() {
				pruneCtx, pruneCancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer pruneCancel()
				pruneErr = pruneFn(pruneCtx)
			}()
		}
		dispatch(func() {
			// Resolve active UI language on the UI thread so language switches mid-flight render cleanly.
			liveLang := resolveLang()
			if st.BusyScope.Get() == targetScope {
				st.BusyScope.Set("")
			}
			if err != nil {
				st.setRowStatus(targetScope, formatDataClearError(liveLang, err), true)
				return
			}
			if pruneErr != nil {
				msg := strings.TrimSpace(pruneErr.Error())
				if msg == "" {
					msg = "error"
				}
				st.setRowStatus(targetScope, fmt.Sprintf(v092Label(liveLang, "data_clear_partial_checkpoint_err"), msg), true)
				return
			}
			if deleted < 0 {
				deleted = 0
			}
			st.setRowStatus(targetScope, fmt.Sprintf(v092Label(liveLang, "data_clear_done_fmt"), deleted), false)
		})
	}(scope)
}

func renderDataClearPrivacyCard(ctx *ui.Context, state *SettingsState) {
	post := func(fn func()) {
		if ctx != nil {
			ctx.Post(fn)
			return
		}
		fn()
	}
	renderDataClearPrivacyCardWithPost(state, post)
}

func renderDataClearPrivacyCardWithPost(state *SettingsState, post func(func())) {
	if state == nil {
		return
	}
	if state.DataClear == nil {
		state.DataClear = NewDataClearCardState()
	}
	dc := state.DataClear
	if post == nil {
		post = func(fn func()) { fn() }
	}

	ui.Column().Style(styleCard, s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			renderIconTile(iconShield, tokAccentSoft, tokAccentInk)
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(func() string { return v092Label(state.Lang.Get(), "data_clear_card_title") }).Style(styleBodyLabel)
				ui.Text(func() string { return v092Label(state.Lang.Get(), "data_clear_card_desc") }).Style(styleMutedCaption)
			})
		})

		for _, rowSpec := range dataClearRows {
			spec := rowSpec
			renderGlacierDivider()
			ui.Dynamic(func() {
				curLang := state.Lang.Get()
				pending := dc.PendingScope != nil && dc.PendingScope.Get() == spec.scope
				busy := dc.BusyScope != nil && dc.BusyScope.Get() == spec.scope
				otherBusy := dc.BusyScope != nil && dc.BusyScope.Get() != "" && !busy
				statusMsg := ""
				if sig := dc.StatusByKey[spec.scope]; sig != nil {
					statusMsg = strings.TrimSpace(sig.Get())
				}
				isErr := false
				if sig := dc.ErrorByKey[spec.scope]; sig != nil {
					isErr = sig.Get()
				}

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(v092Label(curLang, spec.titleKey)).Style(styleBodyLabel)
							ui.Text(v092Label(curLang, spec.descKey)).Style(styleMutedCaption)
						})

						if pending && !busy {
							cancelLbl := v092Label(curLang, "data_clear_cancel_btn")
							ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(cancelLbl).OnClick(func() {
								dc.ResetConfirmation()
							}).Children(func() {
								ui.Text(cancelLbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
							})
						}

						btnLbl := v092Label(curLang, "data_clear_btn")
						btnFg := tokInkPrimary
						btnStyle := styleGhostPillBtn
						if busy {
							btnLbl = v092Label(curLang, "data_clear_working")
							btnFg = tokInkMuted
						} else if pending {
							btnLbl = v092Label(curLang, "data_clear_confirm_btn")
							btnFg = tokStatusDangerFg
						}
						ui.Row().Style(btnStyle, s.NoShrink(true)).Label(btnLbl).Disabled(busy || otherBusy).OnClick(func() {
							if busy || otherBusy {
								return
							}
							clearFn := state.OnClearDataScope
							if clearFn == nil {
								clearFn = dc.OnClearDataScope
							}
							pruneFn := state.OnPruneCompletedCheckpoints
							if pruneFn == nil {
								pruneFn = dc.OnPruneCompletedCheckpoints
							}
							dc.handleRowClickWithLangFn(spec.scope, func() Language {
								if state.Lang != nil {
									return state.Lang.Get()
								}
								return curLang
							}, post, clearFn, pruneFn)
						}).Children(func() {
							ui.Text(btnLbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(btnFg), s.NoWrap(true))
						})
					})

					if statusMsg != "" {
						col := tokStatusOKFg
						if isErr {
							col = tokStatusDangerFg
						}
						ui.Text(statusMsg).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(col))
					}
				})
			})
		}
	})
}
