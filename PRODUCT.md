# Product

<!-- impeccable:product-schema 1 -->

## Platform

adaptive

Native desktop app (macOS 14+, Windows 10/11, Linux Wayland/X11) built on MyGo v1.0 native GPU UI. One shared design language, with per-OS corner radii, vibrancy and window chrome.

## Users

Everyday computer users who do not know what a model, API key or endpoint is. They want to say one sentence and have the computer get the job done: open a site, fill a form, tidy files. The less configuration, the better. Advanced users (custom models, local engines, MCP) are served behind a second layer and never shape the default surface.

## Product Purpose

Dive Makeup lets a person speak or type a request and watch an AI cursor carry it out on their own screen in real time. Success is "say it, watch it happen": after a model is configured, the product works out of the box, the first task succeeds within minutes of install, and the user always knows what the AI is doing and can stop it instantly.

## Positioning

A floating desktop companion that acts on the user's real screen, live and visibly, instead of in a remote sandbox or a chat transcript. Every action is shown as it happens (AI cursor, highlights, step status), every risky action can be gated, and Esc stops everything.

## Operating Context

- Lives as a small floating island over whatever app the user is working in; summoned by hotkey, click or voice.
- Typical tasks: open a website in a specific browser, search, fill a form, operate a desktop app, organise files.
- A one-time setup gives screen-recording and (optionally) microphone permission and connects one AI provider.
- A separate Control Center window holds configuration; most users should rarely need it.
- Some users run it fully unattended inside a VM ("Full Auto").

## Capabilities and Constraints

- Voice (realtime or standalone STT/TTS) and typed input; 12 one-key multi-model platforms (incl. MOSS, OpenRouter, Alibaba Bailian), custom endpoints, local engines, CLI subscription bridges.
- Safety modes: Full Auto, AI Auto, Approval (standard/strict), Read-only. Undo for reversible actions; Esc emergency stop.
- The isolated approval window (`cmd/dive-approval`) MUST keep its own distinct "security slate + amber" identity so no model-driven overlay can imitate it. It is out of scope for visual redesign.
- All `AGENTS.md` invariants are binding (UI-thread Signal writes, content protection + capture-side exclusion, read-only AST gates, Zero-MyGo core).
- Layout must fit the established minimum window sizes (Onboarding 680×600, Control Center 920×600) with CJK fonts on all three OSes.

## Brand Commitments

- Name: **Dive Makeup**, with the diving / underwater meaning of the name.
- Mascot: **Dive**, a round blue character whose face follows the session state. May be redrawn, must stay recognisable.
- Light and dark themes are both required.
- Every user-visible string ships in 8 languages: zh, zh-TW, en, ja, ko, de, es, fr.

## Evidence on Hand

- Real product screenshots: `docs/screenshots/`, macOS VM captures under the session artifact folders.
- Existing illustration set: `internal/ui/assets/` (Glacier Fluent era) and Skylight candidates (not adopted).
- No customer testimonials, usage numbers or benchmarks exist; do not fabricate them.

## Product Principles

1. Say it, watch it happen: the default path from intent to visible action is one sentence and zero configuration.
2. The screen is the stage: the AI's actions on the user's real desktop are the main show; our own UI stays small and out of the way.
3. Always legible, always stoppable: the user can tell at a glance what the AI is doing and stop it in one key.
4. Complexity lives one layer down: models, keys, engines and policies exist, but never stand between a new user and their first task.

## Accessibility & Inclusion

WCAG AA contrast (≥ 4.5:1 body text) in both themes; status never colour-only; all motion respects OS and in-app Reduce Motion; full keyboard operation except where the approval security model deliberately blocks keyboard activation.
