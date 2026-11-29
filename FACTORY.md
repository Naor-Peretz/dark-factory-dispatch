# The factory

Four seats in one Band room. A stage specification goes in; a ship decision comes out.
The only human input is the dispatch that starts each stage.

> **Status.** The factory below is built and has been run end to end many times. The
> measured figures in "What it cost" come from those runs, which were made against a
> different specification while the factory itself was being developed — they describe
> the factory's behaviour and cost, not a dispatch stage. Stage folders and the submitted
> room come from the dispatch run.

## The seats

| Seat | Harness / model | Owns | May not |
|---|---|---|---|
| **Coordinator** | Claude Code · claude-opus-5 | The plan, the acceptance criteria, the roster | Write code; it has no checkout |
| **Implementer** | Claude Code · claude-sonnet-5-5 | Working code, one complete folder per stage | Declare its own work correct; edit a check |
| **Reviewer** | Claude Code · claude-sonnet-5-5 | Evidence — observed behaviour, pasted in full | Fix code; approve anything |
| **Arbiter** | Claude Code · claude-opus-5 | The SHIP / BLOCKED verdict | Write code, run checks, or produce evidence |

Each seat is a Band-owned runtime that Band starts itself, created with `band agent
create --transport claude-code-cli`. Its mandate is **live-linked** to the file in
`mandates/`, not pasted into a settings box: the mandate in this repository is literally
the instruction the seat runs, so the two cannot drift apart.

Three coding seats and one that only reads evidence and rules. The split is the point:
the seat that writes the code is never the seat that says it works, and the seat that says
it works is never the seat that decides it ships.

## Design choices, and what each one cost

**Handoffs are envelopes, not pointers.** A Band mention carries no context: the seat
addressed sees only the message sent to it, cannot read room history, and can never look
the message up later. So every handoff restates the task, the specification, the full
acceptance criteria and every open finding. It costs tokens — the same criteria travel
the room on every hop — and it is the single reason the factory does not stall. The
alternative, "see my earlier message", fails silently: the receiver sees nothing at all
and the work is simply lost.

**Role boundaries are enforced by workspace, not by instruction.** The Coordinator and
Arbiter are given a workspace of their own that holds no code. Telling a seat not to edit
code is a request; not giving it the code is a boundary. This cost one design round to
discover and has never been violated since.

**The reviewer's checks are not the author's.** A critic that runs the author's own tests
is not a check, and one that can edit them is no check at all. The Reviewer runs the
independent checks the task names, exactly as named, and may not modify them.

**Evidence is bound to the tree it was measured against.** The Reviewer records the state
of the checkout before its first check and after its last, and the Arbiter blocks
evidence that is unstamped or whose two readings disagree. This exists because it already
went wrong: a verdict once shipped a feature that was not in the tree, because it ruled
on a report that had outlived its subject. The independent checks failed half their cases
against the code that was actually there at the moment of that verdict.

**The verdict blocks by default.** Absence of evidence is not evidence. The most
instructive run of the whole build was a BLOCKED verdict on work that passed 7 of 7
acceptance checks and 11 of 11 repository tests — and it was right: defaults were never
exercised, "from a clean checkout" was never demonstrated, and no baseline diff proved an
untouched file. It had found a genuine hole in the acceptance criteria themselves.

## How the factory catches and recovers from bad work

- **A failure returns as a numbered finding, not as "it failed."** The implementing seat's
  next message must answer that specific defect and say why it is resolved. A finding it
  believes is wrong must be argued, never silently dropped.
- **Vacuous passes are called out.** Before a feature exists, some checks pass for the
  wrong reason — a limit is trivially not exceeded when nothing is counted. The Reviewer
  must show, per criterion, the assertion that *could* have failed.
- **New checks must fail on the baseline for behavioural reasons.** A check that fails only
  because of an unknown argument is weak evidence. This rule is itself a lesson the
  factory worked out during a run and then applied to later ones.
- **An unfinished run is not a result.** A command that timed out, was interrupted or came
  back truncated is reported as missing evidence and never folded into a pass count. The
  Arbiter blocks on it exactly as on no evidence.
- **Three strikes breaks a loop.** Two seats once traded notifications for seven
  consecutive turns, each correctly declining the other, until a human killed it. Neither
  was wrong and neither noticed. With no human in the inner loop, noticing is part of a
  seat's turn.

## What it cost

From the factory's development runs, measured rather than estimated:

| | |
|---|---|
| Complete cycles run end to end | 10 |
| Model spend across all four seats, ten cycles | **≈ $1.46** |
| Authentication | Local Claude Code subscription — no API key, no per-token billing |
| Protocol tests, runnable with no Band account and no model key | 38 |

The cost is low because the seats are cheap to coordinate, not because they do little: the
expensive part of a cycle is the implementing and reviewing seats running real checks.

## Failures that were ours, not the protocol's

Recorded honestly, because they are what a team standing this factory up would hit:

- **A plan-only permission mode silently mutes a seat.** It blocks *every* tool call,
  message sending included, so a seat composes a perfect handoff and then cannot send it.
  The room logs a refusal and the turn ends with no reply.
- **Accepting edits does not imply accepting shell commands**, so the reviewing seat could
  not run its checks. It responded by refusing to pass work it had not tested — which is
  the system working.
- **Auto-accepting approvals announces each one in the room**, another seat answers the
  announcement, and two seats loop.

Every one of these was in the harness, not the protocol, and none could have been fixed by
better wording in a mandate.

## Standing this factory up

`mandates/` and this file are enough. Create at least three seats in Band Desktop, give
each the mandate named after it, confirm that direct `@handle` messages reach every seat
and that each can reply, then dispatch the task and specification to the coordinating
seat. The mandates name no endpoint, field or error code from any track: point them at a
different problem and they describe the same factory.
