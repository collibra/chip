# Sending the agent's activity

Load this when the agent sends its activity to Collibra, or when the state file doesn't say how Collibra gets it: in step 1 of 8, step 6 of 8 and step 7 of 8. Every change here is shown and needs the customer's yes, as part of that step's changes or on its own.

## How Collibra gets the activity

Record it in the state file as `activity`:

| Value | When |
|---|---|
| `reads` | The agent runs on Databricks (an App, Model Serving, or a Databricks notebook). Collibra reads its activity through Collibra Edge. This is the default on Databricks; use `sends` only when the customer asks for it |
| `sends` | The agent runs anywhere else: a local process or notebook, a container, Kubernetes or another platform. The agent sends its activity through the Guardian SDK. This is the only way there: Collibra Edge reads only Databricks. A pipeline counts by the platform it deploys to |
| `sends-needs-sdk` | As `sends`, but the customer's Guardian SDK can't send yet |
| `unknown` | Nobody knows where the agent runs. No sending steps run; the hand-off note says what each way needs |

A missing value counts as `unknown`. Don't ask about it; say it in one line with the deployment confirmation. When a later step learns where the agent runs (the customer says, or answers "Does your agent run on Databricks?" in step 7 of 8), record it then and run the sections below that are still missing.

## 1. The SDK can send

The `collibra_sdk` wheel holds `collibra_sdk/guardian/_push.py` (read the wheel's file list), or, for an SDK already installed, `python -c "import collibra_sdk.guardian._push"` works with the project's environment.

If not, don't stop: "Your Guardian SDK `<version>` can't send your agent's activity to Collibra yet. Everything else works, but Collibra won't see your agent's activity until you update it. Ask Collibra for the latest Guardian SDK files." Record `sends-needs-sdk` and skip sections 2 to 4.

When the customer has the newer files and says "continue": replace the Collibra wheels in `vendor/` with the new ones and install them, shown as a change and asked like step 1 of 8; check again; if the SDK can now send, record `sends` and go on with section 2.

## 2. The conversation behind an issue

Ask (header `Details`): "When Guardian stops or flags something, should your agent also send the conversation behind it, so you can see in Collibra what was said? Collibra keeps it only if your company allows collecting payloads."

- **Yes (default)**: "Collibra shows what was said, when your company allows it."
- **No, only that a rule was broken**: "Collibra shows which rule was broken, not what was said."

Write it as `send_payloads` (`true` or `false`): in `collibra-guardian.toml`; on a Databricks App, also `COLLIBRA_GUARDIAN_SEND_PAYLOADS` in `app.yaml`'s environment; on Model Serving, in `agents.deploy`'s `environment_vars` (no deploy script: in the deploy steps), because the settings file isn't deployed with the model.

## 3. Where to send it (step 6 of 8)

With the rules file and its setting, in the same change:

- `url`: the Collibra address, the scheme and host of a Collibra link a tool returned in this conversation (for example the agent's link). If no tool returned one, ask for the address (free text). Never guess it.
- `username`: the Collibra user the agent sends as. Ask (free text): "Which Collibra user should your agent send its activity as? Best is a user made only for this agent."
- Where: in `collibra-guardian.toml`; on a Databricks App, as `COLLIBRA_GUARDIAN_URL` and `COLLIBRA_GUARDIAN_USERNAME` in `app.yaml`'s environment; on Model Serving, in `agents.deploy`'s `environment_vars` (no deploy script: in the deploy steps).
- If the agent already has one of the two, show it and add only the other.

**Never ask for the password, and never write it.** The SDK reads it only from the `COLLIBRA_GUARDIAN_PASSWORD` environment variable, which the customer sets as a secret where the agent runs (section 4).

If the customer has no user yet, the rules file still goes ahead without `url` and `username`. Give the message for the administrator: "Here's a message you can send to your Collibra administrator:" then, in a code block: "Hi, I'm setting up Collibra Guardian for our AI agent `<agent>` (`<agent link>`). Could you create a Collibra user for it, so the agent can send its Guardian activity to Collibra? Only the agent uses it. Please tell me the username, and give the password to whoever deploys the agent." Then: "When you have the username, type "continue"." On "continue", show the two lines and ask before writing them.

## 4. The password, in the deploy steps

Once `url` and `username` are set, add before the deploy steps: "Before your agent starts, set `COLLIBRA_GUARDIAN_PASSWORD` to the password of `<username>` where it runs, as a secret: `<how, for the platform>`. Don't paste the password here."

| Where it runs | How |
|---|---|
| Locally, or from a notebook | In the terminal or the service that starts the agent |
| A container, Kubernetes or another platform | The platform's own secret store, for example a Kubernetes Secret |
| A Databricks App | A secret resource that `app.yaml` reads with `valueFrom` |
| Model Serving | `"{{secrets/<scope>/<key>}}"` in `environment_vars` |

The password itself never goes in a file; only the reference to the secret does.

## 5. The status (step 7 of 8)

First, without reading the status:

- `sends-needs-sdk`: "Collibra won't see your agent's activity until you update the Guardian SDK." Offer section 1's way back.
- No `url` or `username` in the settings yet: say Collibra is waiting for the agent's Collibra user, and give the administrator message again.

Then `get_agent_guardian_status`:

| Collection | What it means | Do |
|---|---|---|
| `OK` | Collibra receives the agent's activity | Step 2 of the activity step |
| `SILENT` | Collibra received activity from the agent before, but nothing for a few hours | The checklist below |
| No `collection` block, or `NOT_COLLECTED` (a Databricks agent that sends) | Collibra hasn't received anything from the agent yet (or an older Collibra doesn't say) | Before the deploy, or before the agent has handled a message, this is expected: say so and offer to check again later. Otherwise the checklist below |
| `LAGGING` or `FAILING` | Collibra also reads this agent through Collibra Edge | The Edge table in the activity step |

The checklist, in plain words: is the agent running, and did it start after the settings were added; has it had no messages for hours (then this can be expected: send it a message and check again later); is `COLLIBRA_GUARDIAN_PASSWORD` set where it runs, for the user in `username`; can it reach the Collibra address in `url`; do its logs show a warning from `collibra.guardian` about sending? The warning names the reason, for example a wrong user or password. Never ask for the password. If the cause isn't there, `references/verify-and-diagnose.md`.
