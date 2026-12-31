# Combo Intelligence

A combo is one model name for clients, backed by an ordered list of group and model pairs. Clients keep using the same name while administrators change what is behind it.

Open **Combo Intelligence** in the admin menu to create one.

When you add a model, the list shows which accounts in the group serve it, and `account → upstream model` when an account maps the name to another one. Accounts that are paused, limited or cooling down are marked. Search works with model, account and upstream names. Models no account can serve are left out; a typed name is checked the same way.

To keep a combo from using some accounts of a group, open **Accounts** on the model row and uncheck them. The choice belongs to that model in that combo: the accounts still serve other combos and direct requests. At least one account must stay checked, and accounts added to the group later are used automatically.

## How a request is routed

1. The first model that is ready, allowed and able to read the request is used. Any eligible account in its group can serve it.
2. A temporary failure is retried on the same model, up to three attempts in total, with another account when one is free.
3. Rate limits and credential failures move to another account, then to the next model.
4. Timeouts, refused requests and failures that took longer than five seconds go straight to the next model.
5. A model that fails three times in a row rests for 60 seconds. When every model is resting, they are still tried in order. Combos that exclude different accounts rest separately.
6. The client sees an error only after every model has failed, or when part of the answer was already sent.

Every attempt reads the latest saved configuration. Editing, disabling or deleting a combo never cuts off an attempt that is already running.

## Force one model

Use the lightning button in the combo list to make new requests try one model first without changing the priority order. It takes effect on the next request; requests already running finish on their current model. If the forced model is resting, has no ready account, cannot read the request or fails, the priority order takes over. Choose **Follow the priority order** to release it. The editor has the same button on every model row, saved with the rest of the combo.

## Duplicate a combo

**Duplicate and edit** saves a draft copy with every setting and model under a free model ID, such as `work-assistant-copy`, and opens it in the editor. The original does not change.

## Test a combo

The beaker button in the combo list sends one real request through the combo and shows the answer, the model and account that gave it, the effort sent, the time taken and the error of every attempt that failed. It sends a short ping unless you type your own prompt, over the API you choose.

A test follows the same route as a client request: priority, forced model, retries, fallback and effort. It also works on drafts and disabled combos, which clients still cannot call. It uses one of your own API keys that can reach the combo and is billed to that key. The answer is limited to 2,048 tokens; a model with a thinking budget can use that budget on top.

## Supported APIs

| API | Paths |
| --- | --- |
| Anthropic Messages | `/v1/messages`, `/v1/messages/count_tokens` |
| OpenAI Chat Completions | `/v1/chat/completions`, `/chat/completions` |
| OpenAI Responses | `/v1/responses`, `/responses`, `/backend-api/codex/responses` |

Responses over WebSocket and other endpoints reject combo names. Active combos appear in `/v1/models` for keys that can use them.

Every API reaches every model. The request and the answer are converted when the account behind a model speaks another API, and no group setting is needed: **Allow /v1/messages dispatch** and its model mapping apply only to requests that name a model directly. Token counts are estimated locally when the provider cannot count them.

Some GPT-6 models call tools only through the Responses API, or lose reasoning over Chat Completions. A request with tools then uses accounts that support Responses. If the group has none, GPT-6 Sol and Luna answer without reasoning, and stricter models are skipped so the next model answers.

```bash
curl https://your-host/v1/chat/completions \
  -H "Authorization: Bearer $API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"work-assistant","messages":[{"role":"user","content":"Hello"}]}'
```

## Behavior settings

- **Built-in instruction** is added to the client's own instructions and never replaces them.
- **Images and video** are accepted only when the setting is on, and only models that can read the attachment are called.
- **Reads images / Reads video** on each model decides whether it receives them. *Automatic* follows the account's `image_input_models`, then the model details below. Choose *Yes* or *No* to set it yourself.
- **Video** is offered only for models whose accounts can pass it on unchanged, which needs the same API type on both sides. Other API types skip the model for video instead of dropping the attachment.
- **Reasoning effort** follows `minimal < low < medium < high < xhigh < max`. Each model receives the highest level it supports without exceeding the requested one, calculated again for every attempt.
- **Effort sent** on each model fixes one level. The list offers the levels the model supports, and every level while they are not known. The chosen level is always sent, whether the client asks for more, for less or for nothing. The only exception is a tool call that the model can answer only without reasoning: the other models are tried first.

### Model details

Effort levels, images and video come from the public [models.dev](https://models.dev) list. The server keeps a copy in `pricing.data_dir` (`model_registry.json`), refreshes it every six hours and keeps using the last copy when the site is unreachable. Combos and Codex model lists take every effort level from it, GPT and Claude included.

A model is matched by the name sent upstream, after account mapping:

1. the entry of the account's own provider, found by base URL;
2. the entry of the company that made the model;
3. what at least 80% of the listed providers agree on.

When several accounts serve a model, only the levels all of them accept are used. A name that matches nothing, or matches more than one model, is shown as not known and its effort is not sent. A Messages request converted for an OpenAI-style account still gets the gateway's usual default effort. Open **Model details** on the row to match it with a listed model or to set the levels yourself. The labels show the source: automatic, matched or custom.

### Settings a model refuses

Newer Claude models refuse a custom temperature, `top_p`, `top_k` or a fixed thinking budget. A combo leaves those settings out for these models instead of failing. Models that cannot turn reasoning off receive `low` when the client asks for none.

## Access and billing

- A combo can be open to all key groups or limited to selected ones.
- Exclusive and subscription groups behind a combo are used only for people who already have access to them.
- Usage is charged to the original key and its group at the price of the model that answered. Usage records show the combo name as the requested model.
- Balance and rate limits are checked once per request, however many attempts it takes.

## Performance panel

The panel shows requests, success rate, latency, time to first token, switches between models and errors for the last hour, 24 hours or 7 days. It may suggest moving a model down, but the order changes only when an administrator saves it. **Open error log** lists the errors recorded for this combo in the same period, including attempts another model rescued. Attempt records are kept for 30 days and contain no prompts, attachments or keys.

## Configuration

```yaml
gateway:
  combo_attempts_per_model: 3
  combo_retry_window_seconds: 5
  combo_model_rest_seconds: 60
```
