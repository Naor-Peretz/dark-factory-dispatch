# Dark Factory — Dispatch

**Team:** Naor Peretz (solo) · **Track:** dispatch · **Event:** BAND Dark Factory
Buildathon, Tel Aviv 2026

A band of four coding-agent seats takes a stage specification and carries it to a ship
decision with no human in the inner loop. One seat plans, one implements, one produces
evidence, and one rules SHIP or BLOCKED on that evidence alone.

## How to read this repository

| Path | What it is |
|---|---|
| `FACTORY.md` | The factory: the four seats, why the design is shaped this way, what it cost, and how it catches bad work. Start here. |
| `mandates/` | One mandate per seat, named after the seat as the room shows it. Each names the harness, model and effort that seat runs. These are deliberately track-neutral — point them at another problem and they still describe a working factory. |
| `room.json` | The room the band worked in, exported unchanged from the Band console. The event log is the evidence the work was the band's. |
| `usage.json` | Tokens the seats used, per model, written by `python -m harness usage`. |
| `stage-1/` … | One folder per completed stage. Each is a complete, buildable service on its own: source, `Dockerfile` and `RUN.md`. Each is the previous stage carried forward and widened, not a rewrite. |

## The short version of the design

Three mechanisms carry the work, and all three depend on the room rather than on any one
seat being clever:

1. **Dependent handoffs.** The reviewing seat does not return "it failed" — it returns a
   numbered finding, and the implementing seat's next message must answer that specific
   defect. Because a mention carries no context whatsoever, every handoff restates the
   task, the specification and every open finding in full.
2. **An independent reviewer.** The seat that produces evidence is not the seat that wrote
   the code, and it may not edit a check to make one pass.
3. **A verdict that can be blocked.** The deciding seat has no checkout and rules only on
   evidence it can see. Absence of evidence is not evidence, and it blocks by default.

Take the room out of this and none of it works.

## Who wrote the code

Every commit carries one Git identity, which is a mistake of mine, not a sign the code was
hand-written. `COMMIT-TRAIL.md` maps each of the thirteen code commits to the seat that
wrote it and to the room message that named it. `FACTORY.md` explains why it was not
repaired.
