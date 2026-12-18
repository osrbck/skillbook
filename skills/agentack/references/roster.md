# Changing the roster

How to apply a change of who does what (SKILL.md §1). `$A` is the helper command from SKILL.md,
written out in full.

| The user wants | Command |
|---|---|
| a role on another provider | `$A setup --role scout=kiro,claude`. The providers are tried in that order and one left out is not used for the role, so keep the others behind it as fallbacks unless the user wants it exclusive |
| a tier or a kind of work moved ("mechanical", "S1", "the builders") | the same, one `--role` per role of that tier, in one call: S1 mechanical = `scout`, `contract-guard` · S2 build = `backend`, `frontend`, `qa` · S3 plan and review = `architect`, `backend-architect`, `designer`, `reviewer` · S4 = `decider` |
| another model for a tier of a provider | `$A setup --model agy:S2=<model>[@effort]`, then `$A verify` |
| a provider added or removed, or a new priority order | `$A setup --providers a,b,c` (role chains set by hand are cleared), then `$A verify` |
| a provider rated differently for a kind of work | `$A setup --rate agy:backend=3` |
| fallback, second opinion or native subagents on or off | `$A setup --fallback on\|off` · `--second-opinion on\|off` · `--native on\|off` |
| the defaults back, or a roster that looks out of date | `$A setup --providers <the same providers> --reset`, then `$A verify` |
| the models tested again (new plan, a model that was missing) | `$A verify` |

Do what was asked, then warn in one line when the result has a cost: a gate role (`reviewer`,
`architect`, `decider`) on an Auto model, a role on a provider rated weak at it (`fit` ≤ 2), or
a reviewer on the same vendor as the builders.
