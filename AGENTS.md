# AGENTS.md — Maintainer Guide for the `tickernelz/sub2api` Fork

This repository is a deliberately small fork of `Wei-Shaw/sub2api`. The default rule is to follow upstream closely and preserve only the fork-specific behavior listed below.

Read this file before synchronizing with upstream. The goal is a repeatable, low-conflict replay—not a large manual merge.

## 1. Repository contract

| Item | Value |
| --- | --- |
| Fork remote | `origin` → `git@github.com:tickernelz/sub2api.git` |
| Upstream remote | `wei-shaw` → `git@github.com:Wei-Shaw/sub2api.git` |
| Go module path | `github.com/Wei-Shaw/sub2api` — keep the upstream path |
| Main branch | `main` |
| Product version | `backend/cmd/server/VERSION` |

The Go module path intentionally remains `github.com/Wei-Shaw/sub2api`. Any fork commit that introduces `github.com/tickernelz/sub2api` imports must be adapted before it is retained.

Check the upstream remote before a sync:

```bash
git remote get-url wei-shaw || git remote add wei-shaw git@github.com:Wei-Shaw/sub2api.git
git fetch wei-shaw
```

## 2. Fork keep-set

These behaviors are intentional fork features. Preserve their semantics during upstream updates. Do not treat old commit SHAs as the source of truth; locate the current semantic anchors and re-implement the behavior when upstream has moved or refactored the code.

### A. Keep OpenAI OAuth accounts schedulable after `refresh_token_reused`

When an OpenAI OAuth refresh reports `refresh_token_reused`, do not immediately mark the account failed or unschedule it. The error means that the refresh token was consumed or rotated; it does not by itself prove that the current access token is unusable.

Required behavior:

- Keep the account schedulable.
- Mark the account as requiring re-authentication.
- Expose the warning in the admin account UI.
- Preserve upstream privacy and scheduler-state behavior.
- Keep `openai_requires_reauth` and the `openai_refresh_token_` scheduler-neutral state handling.

Replay anchors:

- `backend/internal/service/openai_refresh_token_state.go`
- `backend/internal/service/token_refresh_service.go`
- `backend/internal/service/openai_token_provider.go`
- `backend/internal/service/token_refresher.go`
- `backend/internal/handler/admin/account_handler.go`
- `backend/internal/repository/account_repo.go`
- `backend/internal/service/admin_account.go`
- `frontend/src/components/admin/account/AccountActionMenu.vue`
- `frontend/src/views/admin/AccountsView.vue`
- OpenAI refresh-state tests and the re-auth warning test

Known replay hazards:

- Preserve upstream `logredact.RedactText` handling when combining the soft-handle branch.
- Keep upstream shadow-aware account and privacy logic.
- If upstream already owns `updateExtraCalls`, `lastExtraUpdates`, or `UpdateExtra`, do not replay duplicate test declarations.
- After upstream introduced `postRefreshStateSync`, clear the reused-token marker after that sync and before privacy calls.
- OAuth refresh fixtures that assert active state must explicitly use `StatusActive`.

### B. Stream stale detection and failover

The fork keeps a shared stream watchdog for active SSE loops. It detects:

- first-token timeout;
- soft inter-event gap warnings; and
- hard inter-event gap timeouts that can fail over before output is committed.

Required invariants:

- Use the shared `StreamWatchdog` and layered `StreamRetrySettings`; do not copy timer logic into individual loops.
- Reset the gap timer on every valid upstream event.
- Retry only before client output is committed.
- Preserve the existing `StreamTimeoutSettings` behavior.
- Keep coverage for the 11 active SSE loops.

Replay anchors:

- `backend/internal/service/stream_stale_watchdog.go`
- `backend/internal/service/stream_retry_settings.go`
- `backend/internal/service/stream_watchdog_integration.go`
- `backend/internal/handler/admin/setting_handler_runtime.go`
- `backend/internal/handler/dto/settings.go`
- `backend/internal/server/routes/admin.go`
- the frontend settings API, view, and translations

Audit after a replay:

- 11 watchdog initializations;
- 11 event resets; and
- 33 `decideStreamStall` calls.

Since the v0.2.37 sync the Antigravity Claude SSE loop is upstream's free function `streamGeminiSSEAsClaude` (`antigravity_gateway_streaming.go`), shared with the Gemini Vertex compat path. It has no service receiver, so the watchdog is a parameter: Antigravity passes `newStreamWatchdogForPlatform(..., PlatformAntigravity)`, Vertex passes `nil` (no watchdog, as before the sync). The initialization for that loop lives at the caller.

Do not apply the generic SSE watchdog to these paths:

- native OpenAI `/v1/responses`, which has its own first-semantic-output staging and retry lifecycle;
- OpenAI Live, which has a separate WebSocket/session retry lifecycle.

### C. Harmony channel-token neutralization

Before sending an OpenAI Responses request upstream, neutralize the literal harmony channel token that can trigger the upstream `invalid_prompt` request guard. Replace the two ASCII pipes inside the exact token with fullwidth pipes. Do not rewrite unrelated harmony tokens or ordinary `analysis` text.

Required invariants:

- Keep the byte fast path and the JSON-aware fallback.
- Preserve large JSON numbers with `json.Decoder.UseNumber()`.
- Use copy-on-write behavior for decoded maps; do not mutate caller-owned maps.
- Keep the default enabled when configuration is absent.
- Preserve `invalid_prompt` observability without changing response or failover semantics.

HTTP replay anchors:

- `backend/internal/service/openai_gateway_forward.go` — rewrite builder
- `backend/internal/service/openai_gateway_passthrough.go` — passthrough builder

WebSocket replay anchors:

- `backend/internal/service/openai_gateway_request_body.go`
- `backend/internal/service/openai_ws_forwarder_payload.go`
- `backend/internal/service/openai_ws_forwarder_ingress.go`
- `backend/internal/service/openai_ws_forwarder_v2.go`
- `backend/internal/service/openai_ws_v2_passthrough_adapter.go`

Keep the `NeutralizeHarmonyChannelToken` configuration field and its default. Audit every current HTTP and WebSocket `response.create` boundary after an upstream transport refactor.

### D. Provider-aware gateway `service_tier` controls

This feature is separate from the existing `openai_fast_policy_settings`. It controls the outbound request field, while the existing fast policy still performs its own filter/block/force processing afterward.

Scope:

- OpenAI API-key and OAuth gateway routes.
- Anthropic API-key gateway routes.
- Modes: `disabled`, `fill_missing`, and `force`.
- Provider-native values only.

Accepted values:

- OpenAI: `auto`, `default`, `flex`, `priority`, `scale`; `fast` normalizes to `priority`.
- Anthropic: `auto`, `standard_only`.

Deliberate exclusions:

- OpenAI account types outside API-key and OAuth.
- Vertex, Bedrock, Antigravity, Gemini, and custom-compatible providers.
- Anthropic `count_tokens` requests.
- The existing `openai_fast_policy_settings` behavior and storage key.

Required invariants:

- `disabled` is a true no-op.
- `fill_missing` preserves a non-empty client value.
- `force` replaces the client value.
- Invalid provider values are rejected by backend validation.
- Settings read failures fail open and preserve the request.
- The usage record must be derived from the **final outbound body**, not from a pre-policy request struct. Otherwise a forced `priority` request can be billed correctly while the UI incorrectly displays `Standard`.

Setting key and replay anchors:

- `gateway_service_tier_settings`
- `backend/internal/service/gateway_service_tier.go`
- `backend/internal/service/gateway_service_tier_test.go`
- `backend/internal/service/openai_gateway_request_body.go`
- `backend/internal/service/openai_gateway_forward.go`
- `backend/internal/service/openai_gateway_passthrough.go`
- `backend/internal/service/openai_gateway_chat_completions.go`
- `backend/internal/service/openai_gateway_responses_chat_fallback.go`
- `backend/internal/service/gateway_upstream_request.go`
- `backend/internal/service/gateway_anthropic_passthrough.go`
- `backend/internal/service/domain_constants.go`
- `backend/internal/handler/dto/settings.go`
- `backend/internal/handler/admin/setting_handler.go`
- `backend/internal/handler/admin/setting_handler_update.go`
- `frontend/src/api/admin/settings.ts`
- `frontend/src/views/admin/SettingsView.vue`
- the English and Chinese admin settings translations

Transport audit:

1. OpenAI HTTP request-body and patch/request-view paths.
2. OpenAI passthrough request builder.
3. OpenAI Chat Completions → Responses compatibility path.
4. OpenAI WebSocket `response.create` frames.
5. Anthropic generic request body before provider sanitization or signing.
6. Usage metadata propagation from each final body into `OpenAIForwardResult`/`UsageLog`.

The feature is fork-only until upstream provides an equivalent implementation. If upstream moves a function, port the behavior to the new choke point instead of preserving a stale file-local patch.

### E. OpenAI Responses input metadata compatibility (SUPERSEDED BY UPSTREAM)

Upstream adopted a reactive mechanism (`normalizeOpenAIResponsesRejectedFieldRetryBody`) that strips `input[N].status` and other rejected fields only after the upstream returns an explicit rejection, then retries once. This supersedes the fork's earlier proactive status stripping, which conflicted with upstream's retry tests and semantics.

Current required behavior:

- Do NOT re-introduce proactive top-level `status` stripping of `input[]` items; upstream's reactive rejected-field retry owns that behavior.
- Preserve upstream's invalid replayed-ID sanitization (`sanitizeOpenAIResponsesInputItemIDs`, ID/call_id namespace checks) — the fork keeps this function but must not extend it to strip `status`.
- The OAuth/Codex map-level filter must NOT strip `status` anymore; upstream handles it reactively.

Replay anchors:

- `backend/internal/service/openai_responses_item_id.go`
- `backend/internal/service/openai_gateway_forward.go`
- `backend/internal/service/openai_responses_rejected_field_retry.go`

Replay hazards:

- If upstream changes its rejected-field retry semantics, re-evaluate whether proactive stripping is needed again.
- Do not replay old fork commits `fix(openai): strip unsupported Responses input status` verbatim; their proactive stripping now breaks upstream tests (`TestOpenAIGatewayService_OAuthRetriesExactRejectedStatus`).

### F. Preserve `max` reasoning effort for OpenAI API-key Chat Completions

Direct OpenAI-compatible API-key Chat Completions upstreams can support `reasoning_effort: "max"` for models outside the built-in GPT-5.6 catalog, such as DeepSeek models. The raw request path already forwards the client value unchanged; usage metadata must not relabel it as `xhigh`.

Required behavior:

- Preserve explicit `max` as `max` in usage metadata for the raw OpenAI API-key `/v1/chat/completions` path.
- Keep the request body pass-through unchanged; do not map outbound `max` to `xhigh`.
- Keep Responses and OAuth/Codex normalization semantics separate unless their upstream contract changes.
- Preserve existing normalization for `minimal`, separator variants, and other known effort values.

Replay anchors:

- `backend/internal/service/openai_gateway_chat_completions_raw.go`
- `backend/internal/service/openai_gateway_request_body.go`
- `backend/internal/service/openai_gateway_chat_completions_raw_test.go`

The fork-specific normalizer exists because model catalogs cannot enumerate every OpenAI-compatible provider's supported effort values. Upstream still decides whether the forwarded value is accepted.

### G. Restore mimicked tool names across streamed fragments on the Anthropic API-key passthrough

Claude Code mimicry renames client tools to fake names before the request goes upstream (`bash` -> `extract_bas03`, `session_x` -> `cc_ses_x`) and restores the real names on the way back. A fake name inside a tool's arguments can be split across two `content_block_delta` lines, so a per-line replace misses it and the client calls a tool that does not exist.

Since upstream 30fe563b1 (v0.2.36 sync) the restorer itself is upstream: `toolNameStreamRestorer` and `restoreInto` in `gateway_tool_rewrite_stream.go` cover the native stream and the Chat Completions and Responses bridges. The fork keeps only the Anthropic API-key passthrough wiring, which upstream does not convert:

- `restorePassthroughSSELine` (`gateway_tool_rewrite.go`) drives each passthrough `data:` line through `restoreInto`. A wholly held payload is not emitted (`emit=false`); a tail released at `content_block_stop` goes out first as its own `content_block_delta` event (`extraBefore`). Without a restorer (no dynamic mapping) every line gets the single-line `restoreToolNamesInBytes`.
- `handleStreamingResponseAnthropicAPIKeyPassthrough` (`gateway_anthropic_passthrough.go`) calls it after `staleWatchdog.OnUpstreamEvent()` and usage parsing on the raw line, and keeps draining upstream when a write fails.
- A fully held `data:` line is skipped while its `event:` header was already written; clients tolerate it because SSE dispatches on blank lines. Only the concatenation of fragments is contractual, not fragment boundaries.

Do not re-add a fork restorer type. If upstream changes `restoreInto`, adapt `restorePassthroughSSELine` only.

Verification:

```bash
cd backend
go test -tags=unit ./internal/service/ -run 'RestoreSSELine|RestoreToolNames|AnthropicPassthrough_NestedToolName|ToolNameStream' -count=1
```

`TestGatewayService_AnthropicPassthrough_NestedToolNameSurvivesSplitDeltas` fails when the passthrough call receives a nil restorer.

### H. Meta Muse Code provider (platform `meta`)

Adds Meta Muse Code (api.meta.ai) as a provider: device-flow OAuth login, minted inference
API keys, the Muse client identity headers, the mandatory `muse` tool namespace, a
credential-scoped throttle path, and a Muse model catalog (live upstream discovery with a
static fallback). Details for operators live in `docs/META_PROVIDER.md`; this entry is the
replay contract.

Required behavior:

- Platform `meta` stays registered in `backend/internal/domain/platforms.go` with the OpenAI gateway, and a `ProviderProfile` stays registered in `backend/internal/service/provider_profile.go` with `Routing: ProviderRoutingByModel`, `*` matched to `responses`, and both protocol base URLs pointing at `https://api.meta.ai/v1`.
- Every inference request carries the Muse client identity headers and `X-Tbh-Contributor-Mode: 1` for `*-contributor` models (see `backend/internal/pkg/meta/identity.go`). A fresh UUIDv7 session id per request is intentional; do not reuse one session across unrelated requests.
- Tool-bearing Responses requests get the canonical `muse` namespace appended after caller tools, never replacing or reordering them; tool-less requests and requests that already carry the namespace are untouched.
- `AccountTypeOAuth` Meta accounts use the minted `api_key`, never the DCA token, for inference; the token provider mints on demand and persists the key. `AccountTypeAPIKey` accounts never mint.
- Throttling is credential scoped: 429/404 with `error.resets_at` parks the account until that instant; 404 without it gets a 5 minute cooldown. Do not route Meta through the CN frequency-limit fallback, which would shorten a real quota window to seconds.
- Model discovery is live: `buildUpstreamModelsRequest` has a Meta case and the admin provider list returns the upstream `GET {base}/models` result filtered to `muse-*` IDs, falling back to the static catalog in `pkg/meta` when the upstream call fails. That one path feeds the admin account test picker, the `sync-upstream` endpoint, and the create-form preview, so new upstream models appear without a code change.
- `meta_usage_*` extra keys must stay scheduler-neutral (`schedulerNeutralExtraKeyPrefixes` in `backend/internal/repository/account_repo.go`); without the prefix every Meta stream that samples usage would open a durable scheduler change and enqueue an outbox row. `TestMetaUsageSamplingExtraIsSchedulerNeutral` locks it.
- The `response.subscription_usage` event carries the account's current window/weekly usage inline; it is never forwarded to downstream clients. All three response write points strip it for Meta accounts: the streaming loop, the non-stream JSON body, and the SSE-to-JSON aggregation (both the terminal response object and a raw forwarded SSE body). `TestHandleNonStreamingResponse_MetaSSEToJSONStripsSubscription` and `TestHandleNonStreamingResponse_MetaRawSSEDropsUsageEvent` lock the last two. The gateway samples it for Meta accounts and persists utilization/reset ratios in `account.Extra` under `meta_usage_*` keys; the account usage cell renders those sampled windows. There is no Meta usage-polling endpoint (`/v1/usage`, `/muse-code/usage` and similar all return 404), so the usage cell's Query button runs `ProbeMetaSubscriptionUsage`: one streamed `muse-spark-1.3` request capped at 16 output tokens, only on an explicit forced query by an unrestricted admin, never on page load. `TestAccountUsageServiceMetaQueryProbesOnlyWhenForced` locks that.
- Meta reports `created_at` as a float (`1794289515.0`) while `apicompat.ResponsesResponse.CreatedAt` is `int64`, so every event that carries it fails to decode in the Responses-to-Chat-Completions and Responses-to-Anthropic converters, and the terminal `response.completed` is lost (502 `Upstream stream ended without a terminal response event`, or a trailing `event: error` on streams). `wrapMetaCompatResponse` (`meta_compat_body.go`) rewrites those timestamps to integers on both conversion seams and samples `response.subscription_usage` there too. Keep it Meta-only and keep `/v1/responses` passthrough unwrapped. `TestMetaCompatBodyLetsChatCompletionsFindFloatTimestampTerminal` and the Anthropic twin lock it.
- `/v1/models` for a meta group falls back to the Muse catalog (`defaultModelIDsForPlatform(PlatformMeta)`), not the Claude catalog. The catalog and model discovery keep `muse-image-*` (served by the images endpoints below) and drop ids no gateway endpoint serves (`muse-voice-*`, `sam-*`): upstream answers `model_not_found` for `muse-voice-transcribe-1.0` on `/responses` and `/chat/completions`, has no audio route, and `sam-3.1` on `/responses` only returned `429 Service temporarily unavailable` when probed (2026-11-10).
- Pricing: the bundled catalog carries Meta pay-as-you-go prices under plain `muse-*` ids with `litellm_provider: "meta"`, and `PlatformMeta` declares `LiteLLMProvider: "meta"`; `TestDefaultPricingIncludesMetaMuseRates` locks the rates, the Ember 200K tier and the flat image price. The plan-only `muse-wonder-1.0-contributor` and `muse-wonder-full-1.0[-contributor]` have no Meta API price and carry the `muse-wonder-1.0` rates. OAuth (plan) and API key accounts use the same catalog price. Meta `web_search_call` items count as search calls (`billsNativeSearchCalls`) and a meta group without `search_price_per_1k` bills them at $2.50 per 1,000 (`TestMetaForwardResponsesCountsWebSearchCalls`, `TestMetaGroupDefaultsWebSearchGroundingPrice`). `api.meta.ai` is on the billing-probe official-domain list.
- `/v1/images/generations` and `/v1/images/edits` serve meta groups through `OpenAIGatewayHandler.Images` with the group platform passed to `SelectAccountWithSchedulerForImages`. Meta accounts of either type forward through `forwardOpenAIImagesAPIKey` to `{base}/images/{generations,edits}` with the minted API key and the Muse identity headers (`applyMetaImagesClientIdentity`), never the ChatGPT OAuth image path. The upstream model must be `muse-image-*` (`validateUpstreamImagesModel`), so a non-Muse model never reaches Meta and trips the 404 cooldown. Responses are OpenAI-shaped (`data[].b64_json` webp by default, `data[].url` for `response_format: url`, `usage.input_tokens/output_tokens`) and are passed through; 429 `resets_at` parks the account like chat. Billing is the per-image path: group image prices when set, else the catalog `output_cost_per_image` of $0.01, flat for every size (`getDefaultImagePrice` skips the 2K/4K multipliers for `litellm_provider: "meta"`). Groups opt in with `allow_image_generation`, which the group form shows for `meta`. `meta_images_test.go` and `TestGatewayRoutesMetaImagesPathsReachImagesHandler` lock it.
- Meta OAuth accounts get the same model whitelist/mapping/sync section as OpenAI and Grok OAuth in the create and edit modals; the device-flow poll request carries the create-form options (model mapping, temp-unschedulable rules, notes, rate multiplier, load factor, expiry, extra), and the minted credentials always win over request credential fields. Meta is also a scheduling-threshold platform (5h/weekly from `meta_usage_*`) and supports the group OAuth-only filter.
- `dca_token` stays in `SensitiveCredentialKeys` so the admin API never echoes it and a full-object credentials PUT preserves it.

Replay anchors:

- `backend/internal/domain/constants.go` (`PlatformMeta`), `backend/internal/domain/platforms.go`
- `backend/internal/service/meta.go`, `meta_models.go`, `meta_usage.go`, `meta_usage_probe.go`, `meta_compat_body.go`, `meta_gateway_key.go`, `meta_oauth_service.go`, `meta_token_provider.go`, `ratelimit_meta.go`
- `backend/internal/service/openai_gateway_chat_completions.go` and `openai_gateway_messages.go` (`wrapMetaCompatResponse` calls), `backend/internal/handler/gateway_handler.go` (Meta branch in `Models`), `backend/internal/service/admin_group.go` (Meta model candidates, OAuth-only filter), `account_service.go` (OAuth-only check), `account_scheduling_threshold_eval.go` + `domain_constants.go` (Meta threshold), `wire.go` (`metaUsageProber`)
- `backend/internal/service/provider_profile.go`, `account.go` (`GetMetaBaseURL`, `UsesOpenAICodexProtocol` Meta exclusion, `GetOpenAIGateway`-side `IsMeta` branches in `GetOpenAIBaseURL` / `GetCNProtocolBaseURL` / `GetOpenAIProtocolAPIKey`)
- `backend/internal/service/openai_gateway_forward.go` (`buildUpstreamRequest`: Meta OAuth target URL, `EnsureMuseToolNamespace`, identity headers), `openai_gateway_cc_pipeline.go` (identity headers), `openai_gateway_service.go` (`GetAccessToken` Meta branch)
- `backend/internal/service/ratelimit_service.go` (`handleMetaThrottle` hook), `backend/internal/service/ratelimit_meta.go`
- `backend/internal/handler/admin/meta_oauth_handler.go`, `backend/internal/server/routes/admin.go` (`/admin/meta/oauth/device/{start,poll}`, `/admin/meta/accounts/:id/mint`), `backend/internal/handler/wire.go`, `backend/cmd/server/wire_gen.go`
- `backend/internal/pkg/meta/` (client, identity, errors) and its tests
- `backend/internal/server/routes/gateway.go` (`imagesHandler` meta case), `backend/internal/handler/openai_images.go` (request platform), `backend/internal/service/openai_images.go` (`ForwardImages` Meta branch, `validateUpstreamImagesModel`), `openai_account_scheduler.go` (`SelectAccountWithSchedulerForImages` platform override), `account.go` (`SupportsOpenAIImageCapability` Meta), `frontend/src/views/admin/groupsImagePricing.ts`
- `backend/internal/service/upstream_models.go` (Meta case in `buildUpstreamModelsRequest`), `backend/internal/handler/admin/account_handler.go` (Meta branch in `respondAvailableModels`), `backend/internal/service/openai_gateway_response_handling.go` (subscription-usage sampling hooks), `backend/internal/service/account_usage_service.go` (Meta usage dispatch)
- `frontend/src/components/account/CreateAccountModal.vue` / `EditAccountModal.vue` (Meta OAuth model section), `frontend/src/composables/useModelWhitelist.ts` (`museModels` for platform `meta`), `frontend/src/api/admin/settings.ts` (threshold platform), `frontend/src/views/admin/GroupsView.vue` (OAuth-only filter)
- `frontend/src/api/admin/meta.ts`, `frontend/src/components/account/MetaDeviceLogin.vue`, `frontend/src/components/account/MetaUsageCell.vue`, `frontend/src/constants/platformCatalog.builtin.json` (generated), `frontend/src/utils/platformColors.ts`, `frontend/src/components/common/PlatformIcon.vue`

Known replay hazards:

- The platform catalog JSON is generated from the backend: run `UPDATE_PLATFORM_CATALOG=1 go test -tags unit ./internal/service/ -run TestFrontendBuiltinPlatformCatalogInSync` after touching `platforms.go` or `provider_profile.go`, otherwise `TestFrontendBuiltinPlatformCatalogInSync` and several frontend specs fail on a stale JSON.
- `GetCNProtocolBaseURL` and `GetOpenAIBaseURL` must keep their Meta shortcut to `GetMetaBaseURL()`; without it a minted `base_url` is silently ignored because the by-model profile default wins.
- `GetOpenAIProtocolAPIKey` must keep returning the minted key for Meta OAuth accounts. Reverting it to the API-key-only branch breaks account tests and model sync for device-flow accounts.
- The `muse` namespace append must stay inside `buildUpstreamRequest` (and not per endpoint), so the Chat Completions inbound conversion path inherits it too. Moving it into the raw passthrough path would miss converted requests.
- `X-Tbh-Contributor-Mode` is read from the upstream model, not the client model: keep using the body model after mapping.
- `UsesOpenAICodexProtocol` must keep excluding platform `meta`. Upstream keys it on account type alone, so a Meta OAuth account would take every Codex branch: `Host: chatgpt.com` on an `api.meta.ai` URL, a `codex_cli_rs` User-Agent and Codex session headers, which the Muse gateway rejects.
- Muse identity is applied after the passthrough whitelist and the account/ForceCodexCLI User-Agent overrides, and client-supplied Codex headers are dropped for Meta accounts, so exactly one `muse-build` User-Agent leaves the gateway.
- The device flow session store is in-process. Do not move it to Redis without also giving `MetaOAuthService` a way to rebuild the DCA token, otherwise a restart during login loses the minted key.
- Do not add `search_content_types` sanitization by mutating caller tool bytes: Meta rejects the field, and the gateway should reject/strip it at the body-normalization stage rather than in the namespace helper.
- `response.subscription_usage` events must stay suppressed for Meta accounts even when a client sends them in a re-used event shape; forwarding leaks the upstream subscription usage and the tier identifier to downstream clients. Sampling runs after the stream ends, never inline in the read loop.
- Keep the `muse-*` filter on the upstream model list: the same API key may expose unrelated surfaces, and only muse models are addressable through this provider's protocol rules.
- The admin account test sends a `muse-image-*` model (after account mapping) to `testMetaImageGeneration` (`account_test_service_meta_image.go`), which builds the request with the gateway's own `GetAccessToken` + `buildOpenAIImagesRequest`, so the test and `/v1/images/generations` share the URL, minted key and Muse identity. The body is `{model, prompt, n: 1}` only: Meta answers 400 to `aspect_ratio`. The image MIME is sniffed from the `b64_json` bytes (Muse returns WebP). The frontend shows the prompt box and image preview for platform `meta` when the model starts with `muse-image-`. `account_test_service_meta_image_test.go` and the Muse case in `AccountTestModal.spec.ts` lock it.

Verification for this entry:

```bash
cd backend
go test -tags=unit ./internal/pkg/meta/ ./internal/service/ -run 'Meta|TestMeta|TestHandleUpstreamErrorMeta|TestPlatformList|TestRoutesByModel|TestProviderProfile|TestMatchingPlatforms|TestCompositeGroupScheduler' -count=1
```

Frontend: `src/components/account/__tests__/MetaDeviceLogin.spec.ts`, `src/constants/__tests__/platforms.spec.ts`, `src/components/account/__tests__/credentialsBuilder.platformCatalog.spec.ts`.

### I. Account test picker lists every configured model

The "Select Test Model" list in the admin Test Account Connection dialog (`GET /api/v1/admin/accounts/:id/models`) offers every model the account can be asked for, on every platform: the platform defaults it serves, then every exact source name of the stored `credentials.model_mapping` (custom models and aliases), even when the upstream `/v1/models` catalog does not list the alias target.

Invariants:

- One rule, `service.AccountTestModels` (`backend/internal/service/account_test_models.go`): no stored mapping keeps the full default list; with a mapping, a default stays only when `IsModelSupported` admits it (exact key or wildcard), and wildcard keys themselves are never listed.
- OpenAI keeps the shared discovery catalog and its cache untouched; `FetchOpenAIAccountModels` appends the configured names on its own copy. Passthrough without the model filter ignores the mapping, so a leftover mapping adds nothing (issue #4936).
- Anthropic and Gemini OAuth, Grok, Meta (live and static fallback) and the multi-protocol API-key providers (Kimi, Zhipu, DeepSeek, MiniMax, OpenCode, Command Code, Cline) all go through the same rule. The multi-protocol providers use the account's upstream model list (`FetchUpstreamSupportedModels`) as their defaults and fall back to the Claude list when it fails. Antigravity keeps its stored-mapping list and TypeSafe keeps `jev-latest`.

Replay anchors: `backend/internal/handler/admin/account_handler.go` (`respondAvailableModels`), `backend/internal/service/account_test_service.go` (`FetchOpenAIAccountModels` return), `backend/internal/service/meta_models.go` (`MetaAccountTestModels`).

Verification:

```bash
cd backend
go test -tags=unit ./internal/handler/admin/ -run 'GetAvailableModels' -count=1
go test -tags=unit ./internal/service/ -run 'FetchOpenAIAccountModels|MetaAccountTestModels|AccountTestMeta' -count=1
```

### J. Image input advertised for every provider

The Codex model catalog (`/backend-api/codex/models`, `/v1/models?client_version=`) tells clients which models accept images. Upstream honors the account extra key `image_input_models` and synced metadata for OpenAI, DeepSeek, MiniMax, OpenCode Go and Command Code, and declares Anthropic by name; the fork keeps the declaration and synced-metadata branches for every platform (Zhipu, Kimi, Meta, Grok, Anthropic and any other) so a declared vision model on them is not text-only (for example GLM-5.4, which reads images upstream).

- `groupCodexModelSupportsImageInput` has no platform allowlist; every account that serves the model decides.
- `accountCodexModelSupportsImageInput`: platforms outside the upstream branches answer from `image_input_models` first, then the synced `upstream_model_metadata` input modalities (models.dev or the upstream list), else text only. Grok also honors the declaration before its official-host list. Anthropic keeps the declaration and metadata branches, then the Claude name fallback.
- MiniMax follows upstream: official hosts (`api.minimax.io`, `api.minimax.cn`, `api.minimaxi.com`, `api-us.minimax.io`) advertise the documented MiniMax Codex vision models (`officialMiniMaxCodexImageInput`); a relay endpoint stays text-only unless it declares `image_input_models` or synced metadata. The image-input manifest test pins both cases.
- Gateway forwarding never strips images by platform; the catalog is the only capability gate in sub2api. A text-only upstream model (for example `glm-5.3`) is rejected by the upstream itself.

Declare a model the registry does not know yet through the admin account API: `extra.image_input_models: ["glm-5.4"]`.

Verification:

```bash
cd backend
go test -tags=unit ./internal/service/ -run 'TestBuildCodexModelsManifestForGroupUsesImageInputForEveryProvider|TestBuildCodexModelsManifestForGroupUsesDeclaredImageInputModels' -count=1
```

### K. Experiential Labs provider (platform `experiential`)

Experiential Labs (`https://docs.experientiallabs.ai`, base `https://api.experientiallabs.ai/v1`) is a multi-protocol API-key provider in the fork, not upstream:

- Inference: OpenAI Chat Completions, Responses and Anthropic Messages are native (`/v1`, `/v1/messages` with the bare origin as the Anthropic base); `provider_profile.go` registers `routing: by_inbound` with `default_api_protocol: adaptive`, so an inbound protocol is forwarded on its own endpoint.
- Models: upstream `GET /v1/models` is the catalog (test picker and upstream model sync ride the standard multi-protocol path); `credentials.model_mapping` still maps client aliases. `LiteLLMProvider` is empty because the pricing catalog has no experiential entry.
- Usage: `ProbeExperientialUsage` reads `GET /api/whoami`, `GET /api/v1/credits`, `GET /api/v1/key` and `GET /api/gateway/keys/{api_key_id}/limits` with the account key and the account's own origin, maps USD credits/limits into `UsageInfo.Experiential`, persists a snapshot to `account.extra` (`experiential_usage_snapshot`, `experiential_usage_sampled_at`) for the account list, and force-probes on demand. The probe is wired into `AccountUsageService` through `experientialUsageProber`, the same seam as `metaUsageProber`.
- Rate windows are display-only: they never pause scheduling; credit exhaustion is left to upstream 402/429 handling.
- Error recovery: 402 and 403 never mark an Experiential account permanently `status=error`. A 402 with an account-action code (`card_required`, `email_unverified`, `org_under_review`) sets a 10-minute temporary unschedulable window; any other 402 cools down only the mapped requested model for 10 minutes (or the account temporarily when no model was supplied), leaving free models schedulable. A 403 with a model-level code (`model_not_granted`, `model_location_not_supported`, `org_kyc_required`, `uncensored_access_suspended`) cools down only that mapped model; `uncensored_end_user_suspended` and unknown 403 codes fail over without any account or model penalty. Codes are read from `error.code`, the message prefix (`insufficient_credits: ...`), and an Anthropic `permission_error` message saying "not granted" maps to `model_not_granted`. A failed cooldown write never falls back to `SetError`; 401 remains credential-level.
- Images: `/v1/images/generations` already routes through the OpenAI gateway for any OpenAI-gateway platform; the provider needs no image-specific code.
- OpenAI groups draw accounts from the experiential bucket too (`openAIFamilyPlatforms` in `openai_gateway_scheduling.go`): an Experiential account attached to an OpenAI group is schedulable, and an experiential group never borrows OpenAI accounts. Any new platform that should serve OpenAI groups belongs in that helper.
- Frontend: platform catalog entry in `constants/platformCatalog.builtin.json` (drives base-URL presets, protocol rules and the create/edit modals), colors in `utils/platformColors.ts`, provider class in `utils/keyGroupProviders.ts`, group label in `components/keys/UseKeyModal.vue`, and the usage cell `components/account/ExperientialUsageCell.vue` rendered from `AccountUsageCell.vue`.

Verification:

```bash
cd backend
go test -tags=unit ./internal/service/ -run 'Experiential|OpenAIFamily' -count=1
cd ../frontend && ./node_modules/.bin/vue-tsc -b
```

### L. Anthropic model restriction and upstream model sync for every auth type

The Anthropic provider exposes the same whitelist / custom `model_mapping` editor and live upstream-model sync as other providers, for every Anthropic auth type (OAuth, setup-token, API key, Bedrock, Vertex service account).

- Frontend: `CreateAccountModal.vue` and `EditAccountModal.vue` render the model restriction tabs for Anthropic OAuth/setup-token and the created Vertex service account; the Bedrock selector passes `account-id` so the sync button is enabled. OAuth creation paths (auth-code exchange and cookie/setup-token session import) and Vertex service-account creation persist `credentials.model_mapping`. Upstream sync on saved accounts runs from the edit modal (create forms have no saved account id).
- Backend mapping: `resolveAnthropicGatewayModel` applies explicit account `model_mapping` before provider-native normalization for OAuth/setup-token/API-key/Vertex/Bedrock across `Forward`, `ForwardAsChatCompletions`, `ForwardAsResponses`, `ForwardCountTokens` and `claude55` validation. `isModelSupportedByAccount` checks the raw requested name in the mapping before falling back to `claude.NormalizeModelID` / Vertex date-suffix normalization, so short-alias mapping keys stay selectable. Bedrock keeps `ResolveBedrockModelID` for mapping and region-prefix adjustment.
- Upstream sync: Anthropic OAuth (refresh-aware `ClaudeTokenProvider`), setup-token and API key use `GET /v1/models`; Bedrock lists `foundation-models` and `inference-profiles?typeEquals=SYSTEM_DEFINED` on the `bedrock.{region}.amazonaws.com` control plane (SigV4 for `sigv4` credentials, bearer for `apikey`) and maps Bedrock IDs back to public Claude names via `domain.DefaultBedrockModelMapping` (unknown Claude IDs remain raw); Vertex service account lists `v1beta1/publishers/anthropic/models` and keeps `claude-*` IDs.

Verification:

```bash
cd backend
go test -tags=unit ./internal/service/ -run 'TestResolveAnthropicGatewayModelCoversEveryAuthType|TestGatewayService_ForwardAppliesAnthropicOAuthModelMapping|TestIsModelSupportedByAccount_AnthropicOAuthExplicitShortAliasMapping|TestFetchUpstreamSupportedModelsBedrockAnthropic|TestFetchUpstreamSupportedModelsVertexAnthropicServiceAccountPaginatesClaude' -count=1
cd ../frontend && ./node_modules/.bin/vitest run src/components/account/__tests__/EditAccountModal.anthropicModelRestriction.spec.ts src/components/account/__tests__/CreateAccountModal.anthropicModelRestriction.spec.ts
```

### M. Non-stream chat clients answered from a streamed upstream

Upstreams such as `api.inferhub.dev` end a non-streaming Chat Completions at about 120 s and still answer 200 with `finish_reason: stop`, partial content and zero usage. The fork therefore asks those upstreams to stream with `include_usage` even when the client did not request a stream, and builds the non-streaming reply itself.

Scope (each path has its own keep-set commit):

- raw `/v1/chat/completions` for OpenAI-compatible API-key accounts (`openai_gateway_chat_completions_raw.go`, `openai_chat_stream_accumulator.go`);
- the `/v1/messages` chat-completions fallback (`openai_gateway_messages_chat_fallback.go`);
- the `/v1/responses` chat-completions fallback (`openai_gateway_responses_chat_fallback.go`).

Required invariants:

- Always send `stream: true` plus `stream_options.include_usage` on those paths; `ccUpstreamStreamed(resp)` detects an upstream that ignores `stream` and answers JSON with `Content-Type: application/json`, and that reply keeps the buffered path.
- A stream that ends without `finish_reason` or `[DONE]` is a failover error before any byte reaches the client (raw and messages fallback answer 502).
- Assemble the reply from raw chunk payloads with gjson (`newChatCompletionsStreamAccumulator`). Never rebuild it through typed structs: `choices[].logprobs`, `message.annotations`/`audio`, legacy `function_call`, non-standard usage fields such as `prompt_cache_hit_tokens`/`cost` and provider top-level fields such as `citations` must survive.
- Tests that pin an outbound body for a chat upstream expect `stream:true` and `stream_options.include_usage`; add those two fields instead of reverting the behavior (`openai_gateway_kimi_dynamic_tools_test.go`, `openai_messages_effort_policy_test.go`, `openai_gateway_credential_failover_loop_test.go`).

### N. ML.ai provider (platform `mlai`)

Adds ML.ai (browser OAuth login, device token, run lifecycle) as a Chat Completions-only provider.

- Platform `mlai` is registered in `backend/internal/domain/constants.go` and `backend/internal/service/provider_profile.go`; `DefaultMLAIProtocolRules` routes `*` to Chat Completions. `pkg/mlai` holds the client, OAuth service and run model.
- Accounts authenticate with a device token (`mlaiDeviceTokenKey`); `MLAILogin.vue` drives the browser login/callback, `MLAIOAuthService` stores the token.
- Each gateway request drives an ML.ai run through the run pool in `backend/internal/service/mlai_run_pool.go`. The pool key is (account, model): sessions do not get their own run. A run stays reusable until it is closed, reaches the weighted token budget (`mlaiRunTokenBudgetCap`; ML.ai weights input 1x, cache read 0.2x, output 3x), receives 450 requests, comes within `mlaiRunReuseExpiryMargin` (15 minutes) of its expiry, or sits idle for `mlaiRunIdleTTL` (30 minutes); at most `mlaiRunMaxInflight` (4) requests run in flight on one run and `mlaiRunMaxOpen` (32) entries stay open. A rejected run (409 / `run_token_invalid`, budget or step limit) is evicted and the request retries once on a fresh run before the first byte; a transient upstream error keeps the entry open and per-request errors never flip the run finish state. Keep any pool-key change paired with the tests in `mlai_run_pool_test.go`.
- Billing snapshot: `/api/billing` answers period `runs` and `dailyLimits.run_start` (300 runs per day, reset 00:00 UTC). The snapshot is persisted under `mlai_usage_*` in `account.extra` and only advances on a successful billing fetch; passive reads (`source=passive`) serve the stored snapshot and never probe. `MLAIUsageCell.vue` renders period runs, today's runs against the daily limit and the sample time. Today's runs come from the baseline stored at reset in `mlai_usage_daily_baseline` (`mlai_daily_baseline.go`), captured by the run pool sweeper or the first billing probe within 10 minutes after 00:00 UTC; the sweeper keeps account IDs only and loads a fresh account in that window, because request accounts mutate `Extra` concurrently; without a baseline for the current day the cell hides the number.
- Models: `defaultMLAIModelIDs()` is the static catalog (`pixis-opus`, `pixis`, `pixis-sol`, `gpt-6-astra`, `grok-4.7`, `mlai-coder`, `claude-sonnet-5.5`, `claude-fable-5.2`, `glm-5.3`, `ml-ai-forge`), default test model `pixis-opus`.
- Platform catalog JSON, `platformColors.ts`, `keyGroupProviders.ts`, `UseKeyModal.vue` and `PlatformIcon.vue` carry the `mlai` entry; regenerate the catalog with `UPDATE_PLATFORM_CATALOG=1 go test -tags unit ./internal/service/ -run TestFrontendBuiltinPlatformCatalogInSync` after touching `platforms.go` or `provider_profile.go`.

Verification:

```bash
cd backend
go test -tags=unit ./internal/pkg/mlai/ ./internal/service/ -run 'MLAI|Mlai' -count=1
cd ../frontend && ./node_modules/.bin/vitest run src/components/account/__tests__/MLAI
```

### O. Docker upgrade without cutting streams

`deploy/docker-hot-upgrade.sh` installs an image's binary into the running container and signals the upstream supervisor (`backend/internal/server/graceful`). It returns when the new worker serves; the old worker drains in the background.

- The script waits for three supervisor log messages. `deploy/tests/docker-hot-upgrade-test.sh` (CI job `shell`) fails when upstream rewords them; update the script and the test together.
- After an upstream change to `graceful/`, rehearse on a throwaway stack: an open stream must finish across the switch, and recreating the container must cut it.
- Keep every migration compatible with the previous release, because both versions run against the same database during the drain.

### P. Z.AI (platform `zhipu`) 429 scope

Z.AI limits request rate and concurrency per model, while the 5-hour and weekly plan credits are one pool shared by every model.

- `applyZhipuReactive429` (`backend/internal/service/ratelimit_cn_zhipu_429.go`) cools the whole account only for an exhausted plan quota (codes 1308, 1310, 1316-1321 or quota wording) or an empty balance. Every other 429, such as 1302 `Rate limit reached for requests`, cools the (account, model) pair for the configured 429 cooldown.
- A 429 that does not report an exhausted quota never uses the quota snapshot, whatever the snapshot usage is.
- `parseZhipuQuotaResetTime` reads the reset time from both the Chinese and the English wording; both are UTC+8.

Verification: `cd backend && go test -tags=unit ./internal/service/ -run 'Zai|Zhipu' -count=1`

### Q. Claude refusals reach the client as errors and move combos on

A Claude refusal (`stop_reason: refusal`) with no answer used to reach Chat Completions and Responses clients as an empty HTTP 200, and a combo counted it as a success.

- `claudeReplyGate` (`backend/internal/service/claude_refusal_reply.go`) holds `message_start` in the four converted streams until the model starts a block. A refusal before that is an HTTP 400 with the category and explanation; after reasoning only it is a stream error; after text or a tool call the output stays and ends with `content_filter`. Pings are held for at most 10 seconds.
- Native `/v1/messages` keeps Anthropic's own refusal shape outside a combo.
- In a combo, a refusal before output has error class `refused`: the model is not rested, every remaining Claude model is skipped and the next other model answers. When only Claude models are left, the client gets the refusal.
- The request is never rewritten to get past the classifier.

Verification: `cd backend && go test -tags=unit ./internal/service/ ./internal/handler/ -run 'Refus' -count=1`

### Retired fork features

Features removed because upstream now ships an equivalent with the same behavior:

- **OpenAI Responses input metadata stripping** (entry E): superseded by upstream `normalizeOpenAIResponsesRejectedFieldRetryBody`; the fork no longer carries proactive stripping.
- **Frontend audit advisory bump** (`fix(frontend): resolve high-severity audit advisories`): upstream `16ce1caeb` raises the same advisories (axios `^1.21.0`, `es-toolkit@<1.53.1: ^1.53.1`); both lockfiles resolve axios `1.23.0` and es-toolkit `1.54.0`, so replaying the fork commit would only fight the upstream override specifier. Do not reintroduce fork-only audit bumps while upstream keeps the advisories fixed.
- **`vue-i18n` / `@intlify/message-compiler` override carry-over**: upstream `6f13ef21c` already ships `vue-i18n ^11.4.25` and `@intlify/message-compiler 11.4.25`. `frontend/package.json` and `frontend/pnpm-lock.yaml` are byte-identical to upstream, so no separate dependency override is needed after a sync.

## 3. Upstream and workflow divergence

The fork follows upstream `.github/` workflows except for these intentional changes:

| File | Fork-only difference | Reason |
| --- | --- | --- |
| `.github/workflows/release.yml` | `continue-on-error: true` on `Update DockerHub description` | Docker Hub can return `403` even when image publication succeeds |
| All other `.github/` files | No intentional divergence; `cla.yml` is deleted, see below | Follow upstream |

Do not restore an old fork snapshot of `.github/`. Start from the current upstream workflows and re-apply only the one difference above. The fork runs no CLA workflow: `.github/workflows/cla.yml` is deleted here on purpose, and every upstream reset brings it back, so section 4 deletes it again.

### Fork carry-overs that live OUTSIDE the replayed keep-set

A `git reset --hard wei-shaw/main` plus a keep-set replay restores only what the replayed commits contain. Anything the fork fixed inside a `chore: sync fork with upstream` housekeeping commit is **not** replayed and silently reverts to its pre-fix state on the next sync. Restore these explicitly from the previous release before running the gates:

| Path | Why it is carried | Restore with |
| --- | --- | --- |
| `.github/workflows/cla.yml` | Deleted on purpose. Upstream still ships it, so a reset reinstates it; the upstream guard (`github.repository == 'Wei-Shaw/sub2api'`) makes it inert in the fork, yet it still queues a skipped `CLA Assistant` run on every PR | `git rm .github/workflows/cla.yml` |
| `AGENTS.md` | Fork-only doc, untracked and `.gitignore`d after the reset | `git checkout main -- AGENTS.md` then `git add -f AGENTS.md` |
| `frontend/src/views/admin/__tests__/AccountsView.openaiReauthWarning.spec.ts` | Adapted to upstream `df64b5f36`'s `anchorRect` prop contract in a housekeeping commit, so the replay reinstates the stale `position:` version and the CI-critical spec fails | `git checkout main -- <path>` |

Symptom when this is missed: the keep-set replays 15/15 with identical patch IDs, every backend gate is green, and `make test-frontend` still fails on a fork spec. Before re-deriving the fix, `grep` the probe's copy for the current upstream prop names — if it has the old ones, the file simply was not carried.

Prefer folding a recurring adaptation into the product commit it belongs to; only use the carry-over table when the fix has no natural home in the keep-set.

The upstream `.gitignore` ignores `AGENTS.md` (line 130) and `CLAUDE.md`. This fork keeps `.gitignore` byte-identical to upstream and does **not** remove the rule: ignore patterns do not apply to already-tracked files, so the rule is inert while `AGENTS.md` stays tracked. It only bites after a `git reset --hard wei-shaw/main`, which makes the file untracked again; from that point it must be re-added with `git add -f AGENTS.md`. `FORK_KEEP.md` is not ignored and needs no force flag.

## 4. Safe upstream synchronization

Default: merge `wei-shaw/main` into a branch cut from `origin/main` and ship it through a pull request. Feature work reaches `main` through merge commits, so a merge keeps that history and never needs a force push. Count the conflicts first:

```bash
git fetch wei-shaw
git merge-tree --write-tree --name-only origin/main wei-shaw/main
```

Resolve every conflict by keeping the upstream structure and re-applying the fork behavior from section 2. A clean auto-merge is not proof, so before running the gates also check:

- fork-only code that builds or inspects an upstream type (`OpenAIForwardResult`, `apicompat.ChatDelta`) handles the fields upstream added;
- the call counts of entry B;
- a migration number used on both sides is safe, because the runner tracks file names.

Fall back to the full rewrite below only when an upstream refactor makes the merge unreadable.

The following procedure is a maintainer runbook; do not execute destructive steps without explicit authorization for the current task.

```bash
# 0. Inspect the current state and fetch upstream
git status
git fetch wei-shaw

# 1. Create a recovery branch before rewriting history
git branch backup/pre-rewrite-$(date +%Y%m%d-%H%M%S) HEAD

# 1b. Preserve the fork-only docs. Upstream tracks neither AGENTS.md nor
#     FORK_KEEP.md, so step 2 deletes both, and AGENTS.md is matched by
#     .gitignore, so step 3 cannot report its loss.
FORK_DOCS=$(mktemp -d)
cp AGENTS.md FORK_KEEP.md "$FORK_DOCS"/

# 2. Reset the working branch to the current upstream tree
git reset --hard wei-shaw/main

# 3. Check for fork-only leftovers, then restore the fork docs
git status --porcelain
cp "$FORK_DOCS"/AGENTS.md "$FORK_DOCS"/FORK_KEEP.md .

# 4. Find current feature commits by subject, then replay or re-implement them
git log --oneline --all --grep="keep oauth accounts schedulable"
git log --oneline --all --grep="stream stale"
git log --oneline --all --grep="harmony"
git log --oneline --all --grep="service tier"

# 5. Re-apply the one .github divergence, delete the upstream CLA workflow,
#     then re-add the fork docs. AGENTS.md is untracked again after step 2 and
#     is ignored, so it needs -f.
#     git rm .github/workflows/cla.yml
#     git add -f AGENTS.md && git add FORK_KEEP.md
# 6. Update VERSION, run the verification gates, and inspect the complete diff
```

When a cherry-pick conflicts with a major upstream file split:

1. Keep the current upstream file structure.
2. Re-home the fork behavior at the semantic replay anchor.
3. Re-apply the relevant tests and invariants.
4. Search for duplicate declarations and stale imports.
5. Verify runtime call-site cardinality, not just patch application.

Before staging a replay, verify that no fork module path leaked into the code. Scope the check to Go sources and module files: `AGENTS.md` contains the fork name on purpose, so an unscoped grep reports an expected match and gives no signal.

```bash
git diff --cached -- '*.go' backend/go.mod backend/go.sum | grep 'tickernelz/sub2api'   # expected: no output
```

## 5. Verification gates

Run from the repository root. Do not push a synchronization or release commit while a required gate is red or unverified.

Four CI jobs assert the Go toolchain with a hard-failing `go version | grep -q 'go1.27.0'` (`backend-ci.yml` twice, `security-scan.yml`, `release.yml`). `backend/go.mod` declares `go 1.27.0` and carries no `toolchain` directive, so local gates must run on that exact version or their results do not represent CI.

### Backend

```bash
cd backend
export OPENAI_API_KEY=
export PATH="$(go env GOPATH)/bin:$PATH"
go build ./...
go vet ./...
go test -tags=unit ./...
go test -tags=integration ./...
go install golang.org/x/vuln/cmd/govulncheck@latest
govulncheck ./...
```

Use the same `golangci-lint` version as CI, currently v2.13 (see `version:` under the `golangci-lint` job in `.github/workflows/backend-ci.yml`):

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.13.0
"$(go env GOPATH)/bin/golangci-lint" run --timeout=30m
```

Older linter releases cannot analyse this module: v2.9.0 fails every package with `could not load export data ... version 4 is greater than maximum supported version 2` against the Go toolchain pinned in `backend/go.mod`.

`go test ./...` alone is not the CI unit gate because it skips tests guarded by `//go:build unit`.

### Frontend

CI pins pnpm 9 and Node 20 (`pnpm/action-setup@v6` with `version: 9`, `node-version: '20'` in `backend-ci.yml`). Newer pnpm releases no longer read the `pnpm.overrides` field this repo uses, so `pnpm install --frozen-lockfile` fails with `ERR_PNPM_LOCKFILE_CONFIG_MISMATCH` on pnpm 10+. Run the gate on pnpm 9 rather than regenerating the lockfile.

`make test-frontend` calls bare `pnpm`, so installing with pnpm 9 is not enough on its own: the whole gate must resolve `pnpm` to 9. When the system pnpm is newer, put a pnpm 9 shim first on `PATH` for both steps.

```bash
export CI=true
mkdir -p /tmp/pnpm9 && printf '#!/bin/sh\nexec npx -y pnpm@9 "$@"\n' > /tmp/pnpm9/pnpm && chmod +x /tmp/pnpm9/pnpm
export PATH="/tmp/pnpm9:$PATH"
(cd frontend && pnpm install --frozen-lockfile)
make test-frontend
```

`CI=true` is required: without a TTY, pnpm otherwise aborts with `ERR_PNPM_ABORTED_REMOVE_MODULES_DIR_NO_TTY`. Verified green: 14 test files, 171 tests.

`make test-frontend` is `lint:check` + `typecheck` + `test-frontend-critical`, a subset of the suite. When replaying frontend work, also run the full suite and the release-only build steps, which belong to the release job rather than CI:

```bash
cd frontend
export CI=true
./node_modules/.bin/vitest run
./node_modules/.bin/vue-tsc -b
./node_modules/.bin/vite build
```

Use the repository's existing frontend toolchain. Avoid upgrading pnpm or rewriting the lockfile just to run verification. If a tool creates `frontend/pnpm-workspace.yaml` or modifies the lockfile as an artifact, remove the artifact and restore the intentional lockfile state before reporting the result.

Also run focused tests for the feature being replayed. For service-tier work, include the gateway service-tier tests and the OpenAI gateway metadata-propagation regression test.

Always finish with:

```bash
git diff --check
git status --short
```

A timeout, killed process, or environment-blocked command is not passing evidence. Report it as unverified.

## 6. Versioning and release

- The product version is tracked in `backend/cmd/server/VERSION`.
- The release workflow derives the final version from the pushed tag.
- Release tags use `vX.Y.Z`.
- The release workflow builds and publishes multi-architecture images to GHCR and Docker Hub; it does not SSH into or redeploy production.
- CI and Security Scan also run for tag pushes. The tag must point to a commit whose required main-branch gates are already green.

Example release shape:

```bash
echo "0.1.xxx" > backend/cmd/server/VERSION
git add backend/cmd/server/VERSION
git commit -m "chore: release v0.1.xxx"
git tag -a v0.1.xxx -m "Release v0.1.xxx"
git push origin v0.1.xxx
```

Verify published artifacts from workflow output and registry digests. Do not infer publication from a successful local build. A Docker Hub description `403` is non-blocking only for the documented soft-fail step; image publication still needs independent verification.

## 7. Maintainer standards

- Follow upstream for product code unless a behavior is listed in the keep-set.
- Keep fork features separate from unrelated policies and providers.
- Prefer small, semantic replays over giant conflict resolutions.
- Do not add compatibility code for removed historical fork features unless explicitly requested.
- Do not use a commit SHA as the only documentation of a fork feature.
- Do not claim a test, build, release, or publication succeeded without fresh command or workflow evidence.
- Do not commit, push, force-push, change permissions, or modify production as part of routine maintenance unless the user explicitly authorizes that side effect.
- Keep `FORK_KEEP.md` as a pointer only; `AGENTS.md` is the canonical keep/replay document.
