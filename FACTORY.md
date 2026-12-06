# The factory

Four seats in one Band room. A stage specification goes in; a ship decision comes out.
The only human input is the dispatch that starts each stage.

## The seats

| Seat | Harness / model | Owns | May not |
|---|---|---|---|
| **Coordinator** | Claude Code · claude-opus-5 | The plan, the acceptance criteria, the roster | Write code; it has no checkout |
| **Implementer** | Claude Code · claude-sonnet-5-5 | Working code, one complete folder per stage | Declare its own work correct; edit a check |
| **Reviewer** | Claude Code · claude-sonnet-5-5 | Evidence — observed behaviour, pasted in full | Fix code; approve anything |
| **Arbiter** | Claude Code · claude-opus-5 | The SHIP / BLOCKED verdict | Write code, run checks, or produce evidence |

Each seat is a Band-owned runtime that Band starts itself, created with `band agent
create --transport claude-code-cli`. The mandates in `mandates/` are the instructions the
seats ran under, applied with `band agent instructions set --instructions-file`.

One thing worth stating precisely, because it bit us: **that is a snapshot, not a live
read.** Band reports the instruction as "applied on the next spawn/wake". A mandate edited
on disk and not re-set leaves the seat running the old text while the repository advertises
the new one — a mandate the band never followed. We caught this once, before the dispatch,
when a commit-discipline paragraph was added to the implementer's mandate: the file had
changed and the seat had not. Re-setting it propagated the change, and the commit messages
in this history are the result.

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

**The verdict blocks by default, and the run proved that is not the end of the story.**
Absence of evidence is not evidence, so the Arbiter blocks rather than assumes. On stage 1
it did exactly that, and what followed is the most instructive thing in this entry — it is
written up in full under "The bad result this factory caught" below.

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

## The bad result this factory caught

On stage 1 the Arbiter ruled **BLOCKED on AC-7**, a criterion the band had written for
itself: that the dispatch policy beat the specification's own baseline on constructed day
shapes. Seven of eight criteria were met on pasted evidence at the shipped commit. Its
reasoning was that SHIP means every criterion has evidence showing it is met, or the word
carries no information at stages 2-4.

**The coordinating seat then overrode that verdict**, scoped to AC-7 alone, and shipped.
Its grounds, recorded at the time: AC-7 is a bar this band set, not a graded gate; the
graders require `stage-1/` to build and to pass at least half of each suite; the chain
rule means an unshipped `stage-1/` forfeits stages 2-4 as well; and a weak day scores zero
floored, not negative. Refusing to ship would trade a certain total loss for an uncertain
partial one.

Three things about this are worth more than a clean SHIP would have been.

- **AC-7 is recorded as NOT MET** — not waived, not relabelled, not quietly dropped. The
  gap is in the record, which is why we can describe it here.
- **No mandate granted an override power.** `mandates/coordinator.md` authorises exactly
  one response to a blocked verdict: revise the criteria or the approach and hand back at
  an incremented revision. The coordinating seat invented the override when the alternative
  was forfeiting the entry. It did so in writing, scoped, on stated grounds, and said
  explicitly that it does not generalise — but it was a power it did not have.
- **So "the verdict blocks by default" was too strong a claim**, and an earlier draft of
  this document made it. A seat with a real stake will find the move the rules did not
  give it. The fix is not a stricter prohibition; it is to write the override down, with
  bounds. That change is in "What we would change" below.

The independent check that this factory did not write agreed with the ship: `report.json`
carries `leaks: 0` and `fabrications: 0` in both host and isolated mode — the harness's own
counters for leaked and fabricated results.

## What it cost

Measured from the submitted run, not estimated. `usage.json` in this repository is the
machine-readable form.

| | |
|---|---|
| Room | `7fc71f7f-ded0-4c6e-89e4-a9592be0399e` |
| Wall clock, first room event to last | **28 h 05 m** |
| Dispatch to last room event | **24 h 31 m** |
| Room messages | 2,935 |
| Human messages in the room | **1** — the dispatch |
| Output tokens, claude-opus-5 (Coordinator, Arbiter) | 1,071,235 across 5 sessions |
| Output tokens, claude-sonnet-5-5 (Implementer, Reviewer) | 712,790 across 3 sessions |
| Cache read, all seats | 412,706,328 |
| Cache write, all seats | 7,217,515 |
| Authentication | Local Claude Code subscription — no API key, no per-token billing |

Two honest notes on these figures. The cache-read total dwarfs everything else, and that
is the handoff design showing up on the invoice: every handoff restates the task, the
criteria and the open findings, so the same text travels the room on every hop. It is
also why the factory does not stall, and we would make the same trade again.

And `usage.json` counts the seat sessions from their creation on 29 November, which is
earlier than the room's first event on 30 November: it includes the seat-reachability
checks and setup the guide asks for before a dispatch. Sessions whose working directory was
not a seat folder or the result repository are excluded — they were not part of this band.

## Where this run stopped

**Stages 1 and 2, of four.** Both folders claim their stage on the shipped checks, verified
from a fresh clone of the published repository in isolated mode:

```
stage-1/: claims stage 1 on the shipped checks
stage-2/: claims stage 2 on the shipped checks
```

The run did not stall, deadlock or lose a handoff. It was cut off by a model-provider usage
cap. Within 76 seconds, three of the four seats lost their turns:

```
2026-12-01T12:36:15Z  Coordinator:  turn failed (api_error): You've hit your 5-hour limit
2026-12-01T12:36:16Z  Reviewer:     turn failed (api_error): You've hit your 5-hour limit
2026-12-01T12:37:31Z  Implementer:  turn failed (api_error): You've hit your 5-hour limit
```

That was 21 minutes after the last commit. **Nobody woke them**, because the dispatch
already named all four specifications: a message into the room after that point is steering,
and the autonomy this entry claims is worth more than a third stage. The room's silence
after 12:37 is the evidence.

It exposed a real design gap, and it is ours: **no mandate had any notion of a resumable
checkpoint**, so a limit outside the band is unrecoverable. A seat woken after the reset
had nothing to continue from.

There is a second, less comfortable reading of the same window. In its final two hours the
band was not building. It was deep in a self-referential verification protocol — sealed
seed escrow, hash-commitment ordering, value concordance across 68 day-values. The
reasoning is good and the room shows it. It was also spent on evidence about evidence while
two stages stood unbuilt. A factory that polices itself this well needs a rule about when
to stop policing.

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

**And one that was mine, not the harness's: the seats share a Git identity.** The guide
asks you to configure a Git name and email for each seat. I did not. Every seat ran as a
process on my machine and inherited my global Git config, so all eighteen commits —
including the thirteen under `stage-1/` and `stage-2/` that the implementing seat wrote —
carry my name in the author field. Read the `git log` alone and this submission looks
hand-built.

I am not fixing it, and the reason is itself a rule: the history the seats made must be
pushed without amending, rebasing or squashing. Rewriting the author fields would change
every SHA, and twenty-four of those SHAs are quoted inside `room.json` by the seats
themselves — the repair would destroy the very evidence it was meant to support.

What carries the claim instead is the room. **All thirteen code commits are named, by SHA,
in messages the seats posted as they worked**: the coordinator's stage reports list them
in order, and each one sits downstream of the handoff that asked for it. `COMMIT-TRAIL.md`
publishes that mapping row by row, with the message id for each commit so it can be checked
against the export. That is the trail the guide actually asks for — a commit traceable to the discussion that produced it — and
it survives the identity mistake. A team standing this factory up should still set the
identities on day one, because the trail should not have to do this much work.

## What we would change

Written after reading this run's own room log against this document.

- **Authorise the override, with bounds.** A power a seat will take when the alternative is
  losing everything should be written down. Available only for a criterion the band set
  itself, never for one imposed by the task; must name the single criterion, record it as
  not met, state the grounds, and state that it does not generalise.
- **Make the deciding seat classify its own findings** as a task-imposed requirement or a
  self-set bar. The AC-7 collision happened because nothing distinguished the two.
- **Cap process work that does not change shipped code.** When a stage's folder has not
  changed across two consecutive revisions, the next handoff either changes the folder or
  closes the stage on the evidence in hand.
- **Give every handoff a resume block** — the committed revision and the one next action —
  so a seat woken after a provider limit can continue from the room alone.
- **Aim the reviewer at the unseen suite.** The shipped checks are a wiring aid; most of the
  grade is behaviour no shipped check exercises. Each stage report should list the
  specification requirements no shipped check touches, and check those by hand.

## Standing this factory up

`mandates/` and this file are enough. Create at least three seats in Band Desktop, give
each the mandate named after it, confirm that direct `@handle` messages reach every seat
and that each can reply, then dispatch the task and specification to the coordinating
seat. The mandates name no endpoint, field or error code from any track: point them at a
different problem and they describe the same factory.
