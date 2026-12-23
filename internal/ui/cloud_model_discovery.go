package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/media/speech"
)

func normalizedDiscoveryURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func defaultURLForDiscoveryRole(role string) string {
	switch role {
	case "planner":
		return normalizedDiscoveryURL(config.DefaultPlannerBaseURL)
	case "grounding":
		return normalizedDiscoveryURL(config.DefaultGroundingBaseURL)
	default:
		return normalizedDiscoveryURL(config.DefaultCustomBaseURL)
	}
}

func effectiveDiscoveryURLForRole(role, rawURL string) string {
	if clean := normalizedDiscoveryURL(rawURL); clean != "" {
		return clean
	}
	return defaultURLForDiscoveryRole(role)
}

// buildPlatformPatchForEffectiveLang resolves UI.Language="system"/"" using the active UI
// language before calling BuildPlatformConfigPatchDetailed (so MOSS selects the matching
// Chinese/English TTS voice), while preserving the user's original UI.Language preference (DeepSeek P1-1).
func buildPlatformPatchForEffectiveLang(
	base config.Config,
	effectiveLang Language,
	platform config.PlatformID,
	region, customBaseURL, workspaceID, selectedModel string,
) (config.Config, []config.ActivatedRoleCode, error) {
	origLang := base.UI.Language
	input := base
	norm := config.NormalizeLanguageCode(origLang)
	if norm == "" || norm == "system" {
		if effectiveLang != "" {
			input.UI.Language = string(effectiveLang)
		}
	}
	patched, roleCodes, err := config.BuildPlatformConfigPatchDetailed(input, platform, region, customBaseURL, workspaceID, selectedModel)
	if err != nil {
		return patched, roleCodes, err
	}
	patched.UI.Language = origLang
	return patched, roleCodes, nil
}

func localizedDiscoveryRoleLabel(lang Language, role string) string {
	switch role {
	case "planner":
		return v050Label(lang, "rail_planner")
	case "grounding":
		return v050Label(lang, "rail_grounding")
	default:
		return v050Label(lang, "rail_primary")
	}
}

// renderCloudModelDiscoverInlineBtn renders a compact clickable "Fetch models" link button
// inline on the Model caption row (adding zero extra vertical height at 920x600 when idle).
// It reads protoSig and urlSig reactively via Peek() on click per MyGo 1.0 Signals rules.
func renderCloudModelDiscoverInlineBtn(
	state *SettingsState,
	lang Language,
	role string,
	protoSig *ui.Signal[string],
	urlSig *ui.Signal[string],
	keySlot config.SecretKey,
) {
	if state == nil || state.V030 == nil {
		return
	}
	v30 := state.V030
	ui.Dynamic(func() {
		isRoleActive := v30.CloudDiscoverRole != nil && v30.CloudDiscoverRole.Get() == role
		busy := isRoleActive && v30.CloudDiscoverBusy != nil && v30.CloudDiscoverBusy.Get()
		btnLbl := v0716Label(lang, "fetch_models_btn")
		if busy {
			btnLbl = v0716Label(lang, "fetch_models_busy")
		}
		ui.Row().Style(
			s.Padding(s.Pad(0, 6)), s.Radius(999), s.NoShrink(true),
			s.Background(tokSurfaceSubtle), s.BorderWidth(1), s.BorderColor(tokBorder),
			s.Cursor(s.CursorPointer), motionState,
		).Label(localizedDiscoveryRoleLabel(lang, role) + " · " + v0716Label(lang, "fetch_models_btn")).OnClick(func() {
			if busy || v30.OnDiscoverCloudModels == nil {
				return
			}
			rawURL := ""
			if urlSig != nil {
				rawURL = urlSig.Peek()
			}
			cleanURL := effectiveDiscoveryURLForRole(role, rawURL)
			proto := config.CustomProtocolOpenAI
			if protoSig != nil {
				if p := strings.TrimSpace(protoSig.Peek()); p != "" {
					proto = config.CustomProtocol(p)
				}
			}
			excludeDedicated := state.hasHostChangedForSlot(keySlot, cleanURL)
			draftKey := ""
			// Never send an unsaved cloud key draft to a loopback endpoint (Codex P1), and when the
			// host origin changed away from keySlot's persisted host, only allow a vendor-matched draft
			// for cleanURL so an old-host draft cannot leak to the newly edited endpoint (DeepSeek P2-3).
			if state.KeyVault != nil && !config.IsLoopbackEndpoint(cleanURL) {
				if !excludeDedicated {
					if ds := state.KeyVault.DraftFor(keySlot); ds != nil {
						draftKey = ds.Peek()
					}
				}
				if strings.TrimSpace(draftKey) == "" {
					if fb := config.VendorFallbackSecretKeyForURL(cleanURL); fb != "" {
						if ds := state.KeyVault.DraftFor(fb); ds != nil {
							draftKey = ds.Peek()
						}
					}
				}
			}
			v30.OnDiscoverCloudModels(role, proto, cleanURL, keySlot, draftKey, excludeDedicated)
		}).Children(func() {
			ui.Text(btnLbl).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(tokAccentInk), s.NoWrap(true))
		})
	})
}

// renderCloudModelDiscoverResults renders discovery status and clickable discovered model chips
// ONLY when active for role and matching urlSig.Get() (occupying zero vertical space when idle or stale).
func renderCloudModelDiscoverResults(
	state *SettingsState,
	lang Language,
	role string,
	urlSig *ui.Signal[string],
	targetModelSig *ui.Signal[string],
) {
	if state == nil || state.V030 == nil || targetModelSig == nil {
		return
	}
	v30 := state.V030
	ui.Dynamic(func() {
		if v30.CloudDiscoverRole == nil || v30.CloudDiscoverRole.Get() != role {
			return
		}
		if v30.CloudDiscoverURL != nil {
			boundURL := normalizedDiscoveryURL(v30.CloudDiscoverURL.Get())
			rawCur := ""
			if urlSig != nil {
				rawCur = urlSig.Get()
			}
			curURL := effectiveDiscoveryURLForRole(role, rawCur)
			if boundURL != "" && !strings.EqualFold(boundURL, curURL) {
				return
			}
		}
		status := ""
		if v30.CloudDiscoverStatus != nil {
			status = strings.TrimSpace(v30.CloudDiscoverStatus.Get())
		}
		var models []string
		if v30.CloudDiscoveredModels != nil {
			models = v30.CloudDiscoveredModels.Get()
		}
		if status == "" && len(models) == 0 {
			return
		}
		curModel := strings.TrimSpace(targetModelSig.Get())
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			if status != "" {
				fg := tokInkSecondary
				if v30.CloudDiscoverError != nil && v30.CloudDiscoverError.Get() {
					fg = tokStatusDangerFg
				}
				ui.Text(status).Style(s.FontSize(12), s.TextColor(fg))
			}
			if len(models) > 0 {
				const collapsedLimit = 16
				const expandedLimit = 64
				expanded := v30.CloudDiscoverExpanded != nil && v30.CloudDiscoverExpanded.Get()
				capped := models
				if len(capped) > expandedLimit {
					capped = capped[:expandedLimit]
				}
				visible := capped
				hiddenCount := 0
				if !expanded && len(capped) > collapsedLimit {
					visible = capped[:collapsedLimit]
					hiddenCount = len(capped) - collapsedLimit
				}
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
					for _, dm := range visible {
						m := strings.TrimSpace(dm)
						if m == "" {
							continue
						}
						sel := strings.EqualFold(curModel, m)
						bg := tokSurfaceSubtle
						fg := tokInkPrimary
						bc := tokBorder
						if sel {
							bg = tokAccentSoft
							fg = tokAccentInk
							bc = tokAccent
						}
						capTags := modelCapabilityTags(lang, m, "", false)
						ui.Row().Style(
							s.Padding(s.Pad(3, 9)), s.Gap(4), s.Align(s.Center), s.Radius(999),
							s.Background(bg), s.BorderWidth(1), s.BorderColor(bc),
							s.Cursor(s.CursorPointer), motionState,
						).Label(m).OnClick(func() {
							targetModelSig.Set(m)
						}).Children(func() {
							ui.Text(m).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(fg), s.NoWrap(true))
							for _, tag := range capTags {
								t := tag
								ui.Row().Style(
									s.Padding(s.Pad(1, 5)), s.Radius(999),
									s.Background(tokSurface), s.BorderWidth(1), s.BorderColor(tokBorder),
								).Children(func() {
									ui.Text(t).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
								})
							}
						})
					}
					if v30.CloudDiscoverExpanded != nil && len(models) > collapsedLimit {
						if !expanded && hiddenCount > 0 {
							toggleLbl := fmt.Sprintf("%s (+%d)", v050Label(lang, "more_presets"), hiddenCount)
							ui.Row().Style(
								s.Padding(s.Pad(3, 9)), s.Radius(999), s.Background(tokSurfaceSubtle),
								s.BorderWidth(1), s.BorderColor(tokBorder), s.Cursor(s.CursorPointer),
							).Label(toggleLbl).OnClick(func() {
								v30.CloudDiscoverExpanded.Set(true)
							}).Children(func() {
								ui.Text(toggleLbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokAccentInk), s.NoWrap(true))
							})
						} else if expanded {
							toggleLbl := v050Label(lang, "less_presets")
							ui.Row().Style(
								s.Padding(s.Pad(3, 9)), s.Radius(999), s.Background(tokSurfaceSubtle),
								s.BorderWidth(1), s.BorderColor(tokBorder), s.Cursor(s.CursorPointer),
							).Label(toggleLbl).OnClick(func() {
								v30.CloudDiscoverExpanded.Set(false)
							}).Children(func() {
								ui.Text(toggleLbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokAccentInk), s.NoWrap(true))
							})
						}
					}
				})
			}
		})
	})
}

// prioritizeDiscoveredModels orders discovered cloud models so vision-capable models appear first
// (keeping audio-only models excluded) and returns clean deduplicated model IDs.
func prioritizeDiscoveredModels(models []speech.DiscoveredModel) []string {
	vision := make([]string, 0, len(models))
	other := make([]string, 0, len(models))
	seen := make(map[string]struct{}, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m.ID)
		if id == "" || m.AudioOnly || config.IsKnownAudioOnlyModel(id) {
			continue
		}
		key := strings.ToLower(id)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if m.VisionCapable {
			vision = append(vision, id)
		} else {
			other = append(other, id)
		}
	}
	return append(vision, other...)
}

func (a *DesktopApp) resolveCloudDiscoveryKey(
	keySlot config.SecretKey,
	rawDraftKey string,
	baseURL string,
	allowLAN bool,
	excludeDedicated bool,
) ([]byte, error) {
	// Strict loopback isolation (Codex P1): loopback endpoints must NEVER receive cloud key drafts
	// or cloud Keychain slots; resolve only an explicitly matched local loopback token if configured.
	if config.IsLoopbackEndpoint(baseURL) {
		if a == nil || a.Core == nil {
			return nil, nil
		}
		var secretGetFn func(config.SecretKey) ([]byte, error)
		if a.Core.secrets != nil {
			secretGetFn = a.Core.secrets.Get
		}
		tok, err := config.ResolveLocalTokenForURL(a.Core.Config().LocalLLM, "", baseURL, secretGetFn)
		if err != nil && !config.IsSecretMissing(err) && !errors.Is(err, config.ErrSecretStoreUnsupported) {
			return nil, err
		}
		return tok, nil
	}
	if trimmed := bytes.TrimSpace([]byte(rawDraftKey)); len(trimmed) > 0 {
		return bytes.Clone(trimmed), nil
	}
	if config.IsKeylessLocalEndpoint(baseURL, allowLAN) {
		return nil, nil
	}
	if a == nil || a.Core == nil || a.Core.secrets == nil {
		return nil, config.ErrSecretNotFound
	}
	vf := config.VendorFallbackSecretKeyForURL(baseURL)
	if excludeDedicated {
		if vf == "" {
			return nil, config.ErrSecretNotFound
		}
		k, _, err := config.ResolveSecretWithFallback(a.Core.secrets, vf)
		return k, err
	}
	var fallbacks []config.SecretKey
	if vf != "" && vf != keySlot {
		fallbacks = append(fallbacks, vf)
	}
	k, _, err := config.ResolveSecretWithFallback(a.Core.secrets, keySlot, fallbacks...)
	if err != nil {
		return nil, err
	}
	return k, nil
}

func (a *DesktopApp) currentSettingsURLForRole(role string) string {
	if a == nil || a.Settings == nil {
		return ""
	}
	switch role {
	case "custom_primary":
		return effectiveDiscoveryURLForRole(role, signalStr(a.Settings.CustomBaseURL))
	case "planner":
		return effectiveDiscoveryURLForRole(role, signalStr(a.Settings.PlannerBaseURL))
	case "grounding":
		if a.Settings.V030 != nil {
			return effectiveDiscoveryURLForRole(role, signalStr(a.Settings.V030.GroundingBaseURL))
		}
	}
	return ""
}

func (a *DesktopApp) discoverCloudModelsForOnboarding(platform config.PlatformID, rawKey, region, customURL string) {
	if a == nil || a.Core == nil || a.Dispatcher == nil || a.Onboarding == nil {
		return
	}
	seq := a.onboardingCloudDiscoverSeq.Add(1)
	spec, ok := config.LookupPlatform(platform)
	if !ok {
		return
	}
	baseURL := spec.DefaultBaseURL
	if platform == config.PlatformBailian && strings.EqualFold(strings.TrimSpace(region), string(config.QwenRegionIntl)) && spec.DefaultBaseURLIntl != "" {
		baseURL = spec.DefaultBaseURLIntl
	} else if platform == config.PlatformCustomGateway && strings.TrimSpace(customURL) != "" {
		baseURL = strings.TrimSpace(customURL)
	}
	cleanURL := normalizedDiscoveryURL(baseURL)
	keySlot := spec.PrimaryKey
	excludeDedicated := false
	if platform == config.PlatformCustomGateway && !isVercelAIGatewayURL(cleanURL) && spec.FallbackKey != "" {
		keySlot = spec.FallbackKey
		savedOrigin := normalizedOriginFromURL(a.Core.Config().Provider.CustomBaseURL)
		nextOrigin := normalizedOriginFromURL(cleanURL)
		excludeDedicated = savedOrigin == "" || nextOrigin == "" || savedOrigin != nextOrigin
	}

	a.Dispatcher.Post(WindowRoleOnboarding, func() {
		if a.onboardingCloudDiscoverSeq.Load() != seq || a.Onboarding == nil {
			return
		}
		if a.Onboarding.CloudDiscoveredModels != nil {
			a.Onboarding.CloudDiscoveredModels.Set(nil)
		}
		if a.Onboarding.CloudDiscoverURL != nil {
			a.Onboarding.CloudDiscoverURL.Set(cleanURL)
		}
		if a.Onboarding.CloudDiscoverExpanded != nil {
			a.Onboarding.CloudDiscoverExpanded.Set(false)
		}
		if a.Onboarding.CloudDiscoverBusy != nil {
			a.Onboarding.CloudDiscoverBusy.Set(true)
		}
		if a.Onboarding.CloudDiscoverStatus != nil {
			a.Onboarding.CloudDiscoverStatus.Set("")
		}
		if a.Onboarding.CloudDiscoverError != nil {
			a.Onboarding.CloudDiscoverError.Set(false)
		}
	})

	go func(reqPlat config.PlatformID, targetURL string, slot config.SecretKey, draftKey string, excl bool) {
		allowLAN := a.Core.Config().Privacy.AllowLANPlaintextHTTP
		keyBytes, kerr := a.resolveCloudDiscoveryKey(slot, draftKey, targetURL, allowLAN, excl)
		defer config.ZeroBytes(keyBytes)

		matchesSelection := func() bool {
			if a.onboardingCloudDiscoverSeq.Load() != seq || a.Onboarding == nil {
				return false
			}
			if a.Onboarding.SelectedPlatform != nil && a.Onboarding.SelectedPlatform.Peek() != reqPlat {
				return false
			}
			if reqPlat == config.PlatformCustomGateway && a.Onboarding.CustomBaseURLDraft != nil {
				cur := normalizedDiscoveryURL(a.Onboarding.CustomBaseURLDraft.Peek())
				if cur == "" {
					cur = normalizedDiscoveryURL(spec.DefaultBaseURL)
				}
				if !strings.EqualFold(cur, targetURL) {
					return false
				}
			}
			return true
		}

		if kerr != nil {
			a.Dispatcher.Post(WindowRoleOnboarding, func() {
				if a.onboardingCloudDiscoverSeq.Load() == seq && a.Onboarding != nil && a.Onboarding.CloudDiscoverBusy != nil {
					a.Onboarding.CloudDiscoverBusy.Set(false)
				}
				if !matchesSelection() {
					return
				}
				lang := a.currentLangSnapshot()
				if a.Onboarding.Lang != nil {
					lang = a.Onboarding.Lang.Get()
				}
				a.Onboarding.CloudDiscoverError.Set(true)
				if config.IsSecretMissing(kerr) || errors.Is(kerr, config.ErrSecretStoreUnsupported) {
					a.Onboarding.CloudDiscoverStatus.Set(v0716Label(lang, "fetch_models_need_key"))
				} else {
					a.Onboarding.CloudDiscoverStatus.Set(v0716Format(lang, "fetch_models_failed", localizedSettingsError(lang, kerr)))
				}
			})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		discovered, err := speech.FetchModels(ctx, speech.DiscoverOptions{
			BaseURL:               targetURL,
			Protocol:              config.CustomProtocolOpenAI,
			AllowLANPlaintextHTTP: allowLAN,
			APIKeyBytes:           keyBytes,
			ExcludeAudioOnly:      true,
			Timeout:               10 * time.Second,
		})
		ids := prioritizeDiscoveredModels(discovered)
		a.Dispatcher.Post(WindowRoleOnboarding, func() {
			if a.onboardingCloudDiscoverSeq.Load() == seq && a.Onboarding != nil && a.Onboarding.CloudDiscoverBusy != nil {
				a.Onboarding.CloudDiscoverBusy.Set(false)
			}
			if !matchesSelection() {
				return
			}
			lang := a.currentLangSnapshot()
			if a.Onboarding.Lang != nil {
				lang = a.Onboarding.Lang.Get()
			}
			if err != nil {
				a.Onboarding.CloudDiscoverError.Set(true)
				a.Onboarding.CloudDiscoverStatus.Set(v0716Format(lang, "fetch_models_failed", localizedSettingsError(lang, err)))
				return
			}
			if a.Onboarding.CloudDiscoverURL != nil {
				a.Onboarding.CloudDiscoverURL.Set(targetURL)
			}
			a.Onboarding.CloudDiscoveredModels.Set(slices.Clone(ids))
			a.Onboarding.CloudDiscoverError.Set(false)
			if len(ids) == 0 {
				a.Onboarding.CloudDiscoverStatus.Set(v0716Label(lang, "fetch_models_empty"))
			} else {
				a.Onboarding.CloudDiscoverStatus.Set(v0716Format(lang, "fetch_models_found", len(ids)))
			}
		})
	}(platform, cleanURL, keySlot, rawKey, excludeDedicated)
}

func (a *DesktopApp) discoverCloudModelsForSettings(
	role string,
	protocol config.CustomProtocol,
	baseURL string,
	keySlot config.SecretKey,
	rawDraftKey string,
	excludeDedicated bool,
) {
	if a == nil || a.Core == nil || a.Dispatcher == nil || a.Settings == nil || a.Settings.V030 == nil {
		return
	}
	seq := a.settingsCloudDiscoverSeq.Add(1)
	targetURL := effectiveDiscoveryURLForRole(role, baseURL)
	// Enforce host-change guard against the effective role URL even if caller passed blank/unnormalized input (Codex P1).
	if a.Settings.hasHostChangedForSlot(keySlot, targetURL) {
		excludeDedicated = true
	}
	a.Dispatcher.Post(WindowRoleSettings, func() {
		if a.settingsCloudDiscoverSeq.Load() != seq || a.Settings == nil || a.Settings.V030 == nil {
			return
		}
		v30 := a.Settings.V030
		v30.CloudDiscoverRole.Set(role)
		if v30.CloudDiscoverURL != nil {
			v30.CloudDiscoverURL.Set(targetURL)
		}
		if v30.CloudDiscoverExpanded != nil {
			v30.CloudDiscoverExpanded.Set(false)
		}
		v30.CloudDiscoveredModels.Set(nil)
		v30.CloudDiscoverBusy.Set(true)
		v30.CloudDiscoverStatus.Set("")
		v30.CloudDiscoverError.Set(false)
	})

	go func(r string, proto config.CustomProtocol, u string, slot config.SecretKey, draftKey string, excl bool) {
		allowLAN := a.Core.Config().Privacy.AllowLANPlaintextHTTP
		keyBytes, kerr := a.resolveCloudDiscoveryKey(slot, draftKey, u, allowLAN, excl)
		defer config.ZeroBytes(keyBytes)

		matchesSelection := func() bool {
			if a.settingsCloudDiscoverSeq.Load() != seq || a.Settings == nil || a.Settings.V030 == nil {
				return false
			}
			v30 := a.Settings.V030
			if v30.CloudDiscoverRole != nil && v30.CloudDiscoverRole.Peek() != r {
				return false
			}
			if curURL := a.currentSettingsURLForRole(r); curURL != "" && !strings.EqualFold(curURL, u) {
				return false
			}
			return true
		}

		if kerr != nil {
			a.Dispatcher.Post(WindowRoleSettings, func() {
				if a.settingsCloudDiscoverSeq.Load() == seq && a.Settings != nil && a.Settings.V030 != nil && a.Settings.V030.CloudDiscoverBusy != nil {
					a.Settings.V030.CloudDiscoverBusy.Set(false)
				}
				if !matchesSelection() {
					return
				}
				lang := a.currentLangSnapshot()
				if a.Settings.Lang != nil {
					lang = a.Settings.Lang.Get()
				}
				v30 := a.Settings.V030
				v30.CloudDiscoverError.Set(true)
				if config.IsSecretMissing(kerr) || errors.Is(kerr, config.ErrSecretStoreUnsupported) {
					v30.CloudDiscoverStatus.Set(v0716Label(lang, "fetch_models_need_key"))
				} else {
					v30.CloudDiscoverStatus.Set(v0716Format(lang, "fetch_models_failed", localizedSettingsError(lang, kerr)))
				}
			})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		discovered, err := speech.FetchModels(ctx, speech.DiscoverOptions{
			BaseURL:               u,
			Protocol:              proto,
			AllowLANPlaintextHTTP: allowLAN,
			APIKeyBytes:           keyBytes,
			VisionOnly:            r == "grounding",
			ExcludeAudioOnly:      true,
			Timeout:               10 * time.Second,
		})
		ids := prioritizeDiscoveredModels(discovered)
		a.Dispatcher.Post(WindowRoleSettings, func() {
			if a.settingsCloudDiscoverSeq.Load() == seq && a.Settings != nil && a.Settings.V030 != nil && a.Settings.V030.CloudDiscoverBusy != nil {
				a.Settings.V030.CloudDiscoverBusy.Set(false)
			}
			if !matchesSelection() {
				return
			}
			lang := a.currentLangSnapshot()
			if a.Settings.Lang != nil {
				lang = a.Settings.Lang.Get()
			}
			v30 := a.Settings.V030
			if err != nil {
				v30.CloudDiscoverError.Set(true)
				v30.CloudDiscoverStatus.Set(v0716Format(lang, "fetch_models_failed", localizedSettingsError(lang, err)))
				return
			}
			v30.CloudDiscoveredModels.Set(slices.Clone(ids))
			v30.CloudDiscoverError.Set(false)
			if len(ids) == 0 {
				v30.CloudDiscoverStatus.Set(v0716Label(lang, "fetch_models_empty"))
			} else {
				v30.CloudDiscoverStatus.Set(v0716Format(lang, "fetch_models_found", len(ids)))
			}
		})
	}(role, protocol, targetURL, keySlot, rawDraftKey, excludeDedicated)
}
