# Who wrote each commit

The author field in this repository is wrong, and the same for every commit. The seats ran
as processes on one machine and inherited one global Git identity, so `git log` credits a
human for work the band did. The guide asks for a Git identity per seat; I did not set one.
That mistake is recorded in `FACTORY.md` under *Failures that were ours*.

It cannot be repaired. The history the seats made has to be pushed without amending or
rebasing, and twenty-four of these SHAs are quoted inside `room.json` by the seats
themselves — rewriting the author fields would change every SHA and break the citations.

So here is the mapping the author field should have carried. **Every commit below was first
named, by SHA, in a message the implementing seat posted in the room while it worked** —
not by me, and not afterwards. Each row is checkable: open `room.json`, find the message
id, and the commit is named in its text.

| commit | wrote it | announced in room | message id | subject |
|---|---|---|---|---|
| `563157299` | Implementer | 2026-11-30 12:32Z | `c4f09482` | dispatch-s1: engine — state machine, money split, value, admission and dispatch policy |
| `21d9d9727` | Implementer | 2026-11-30 12:32Z | `c4f09482` | dispatch-s1: API — auth, strict validation, idempotency, group-commit journal, state transfer |
| `4584ffdc8` | Implementer | 2026-11-30 12:32Z | `c4f09482` | dispatch-s1: main, Dockerfile and RUN.md |
| `362f19fbc` | Implementer | 2026-11-30 12:41Z | `04be90ee` | dispatch-s1: policy — congestion-priced courier time, no-impossible-order admission, ASAP dispatch |
| `47ab1209d` | Implementer | 2026-11-30 12:47Z | `de242d46` | dispatch-s1: unit tests for the money split, value table, day invariants and journal torn tail |
| `eaea9df78` | Implementer | 2026-11-30 12:51Z | `5386d420` | dispatch-s1: money-split tests for the float traps at prices 1290, 1370 and 1001 |
| `6a1ba71d8` | Implementer | 2026-11-30 13:44Z | `5b767fe6` | dispatch-s1: policy reads congestion as the share of the fleet with a backlog; §12's decisions when nothing is queued (F-1, F-3) |
| `7e65c8d4a` | Implementer | 2026-11-30 15:19Z | `967eef0a` | dispatch-s1: flat acceptance bar; courier-time charge follows the share of the fleet holding a backlog (F-11, F-12, F-15) |
| `afe91e55c` | Implementer | 2026-12-01 10:44Z | `175489e3` | dispatch-s2: capacity, routes, shared travel pay, as_of reads, GET /couriers, the console and the stage-1 import |
| `2215647c7` | Implementer | 2026-12-01 11:11Z | `6af2f7d8` | dispatch-s2: congestion is the larger of the backlog share and the fleet's load, so a fleet of capacity-4 couriers prices its time when it fills |
| `d330aed02` | Implementer | 2026-12-01 11:17Z | `5fe07ac2` | dispatch-s2: a courier that reports may have its remaining stops re-sequenced; tests for the on-its-way rule (a non-own courier's first stop is kept; the own-report exception used, with a mutation check on both) |
| `1a875580d` | Implementer | 2026-12-01 11:56Z | `b87a93b9` | dispatch-s2: RUN.md for stage 2 |
| `5c1eee363` | Implementer | 2026-12-01 12:15Z | `77ff2f65` | dispatch-s2: invariant-4 guard fires at promised_by, not after it (F-32/F-33: non-strict weakly dominates); test with a policy that never dispatches, checked against the strict form |

Generated from `room.json`, which is the whole-room export, not a filtered one.
Reproduce it with:

```sh
git log --reverse --format='%H %s' -- stage-1 stage-2
```

then search `room.json` for any of those SHAs.
