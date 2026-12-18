# The strongest model

How to use the S4 model (`decider`) once SKILL.md calls for it (§5, §7). `$A` is the helper
command from SKILL.md, written out in full.

- **Evidence first.** Before you write its brief, have cheaper roles collect what the decision
  rests on: `scout` for facts in the code (who calls what, which tables and contracts are
  involved, sizes, counts), the architect's notes for the options. The decider should not have to
  go looking.
- **Brief it as a peer** (`$A new-brief decider`): one open question and why it is hard to
  reverse, what is already fixed, the evidence with sources, the options so far, what is unknown.
  For an escalation, the failed attempts and their error output are the evidence.
- **Take the decision and hand the work down.** The architect turns it into the ADR and the plan;
  builders implement. Do not ask the decider for plans, contracts, code or reviews.
- **If it says evidence is missing,** get exactly that with a cheap role and ask once more. Do not
  send it to dig.
- **Second opinion:** when the roster reports `second_opinion` and the decision is hard to reverse
  (data model, auth, breaking contract), dispatch `decider` again with `--avoid <first provider>`
  and the same brief. Do not show it the first answer. If the two disagree, give the user both in
  a few lines and let them choose.
