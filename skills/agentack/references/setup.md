# Setup

How to run `/agentack setup` (SKILL.md §1). `$A` is the helper command from SKILL.md, written
out in full.

Setup is about this machine: which agent CLIs and models to use. It never asks about the
project, the stack or the architecture; that is `init`'s job (SKILL.md §1b). Every machine is
different, so setup is tailored: look first, ask only what this machine leaves open, decide the
rest yourself and say what you decided. Do not walk the user through a fixed script.

**Never ask** which model to use for a tier, whether to substitute a model, or what to do about a
missing model or a provider that is not working. Those are handled automatically (SKILL.md §6)
and reported, not asked.

1. **Look.** `$A detect` → for each provider: installed, version, `auth` hint, `sign_in` command;
   plus `environment` (git repository, project guide, tools) and whether a roster already exists.
   `auth` is only a hint ("ok", "not signed in", "not checked"): never rule a provider out because of it.

2. **Ask only what is open**, in a single round (use the host's question UI when there is one):

   | This machine | What to do |
   |---|---|
   | one provider installed | No provider question. Use it and say in one line that a second provider would add independent review and limit fallback. |
   | several installed | Show the scorecard first (`ratings` per provider from `detect`, as a small table with the scale: what each is rated at, 1–5 per kind of work). Then ask which to use and in which order, offering `suggested_order` as the default; mark "not signed in" ones as needing sign-in but keep them selectable. |
   | two or more selected | Ask whether limit fallback should be on (recommended) or off. With one provider, leave it off without asking. |
   | Claude selected and fallback on | Ask whether to install the status line hook that lets Agentack read Claude's usage (it edits `~/.claude/settings.json` and keeps an existing status line working). |
   | a roster already exists | Show it (`$A roster --md`) and ask only what the user wants to change; keep everything else. |

3. **Apply.** `$A setup --providers a,b --fallback on|off [--threshold 85] --brief`, then
   `$A hook install` only if the user chose it.

4. **Verify.** `$A verify` sends a one-word prompt to every model in the roster (a few tokens
   each), drops models this account does not have (`removed`), tests again the ones that were
   dropped earlier and brings back those that answer now (`restored`), sets aside providers that
   do not answer, and returns `summary`, the roster, `notes` and `next_steps`. This is the roster
   that counts.

5. **Guide.** Go through `next_steps` with the user, most important first:
   - `action` items: say what is wrong in plain words in the user's language, give the `fix`
     (keep commands verbatim so they can be pasted) and what to run afterwards (`then`). When
     `kind` is `unknown` the cause is not known: say so instead of guessing. If you can do the
     fix yourself (create the project guide, for example), offer to.
   - `info` items: one line each, no question.
   Nothing here blocks: continue with whatever works.

6. **Check yourself.** Run the conductor check (SKILL.md §0 step 3) so the user learns now, not
   mid-task, if this session's model is too small to conduct.

7. **Summarize for this user**, in their language, in at most ten lines, from `summary`: which
   providers are in use and which are set aside; who builds, who reviews (and whether that is
   independent), who decides (and whether there is a second opinion); fallback on or off and for
   whom usage is measured; what was dropped and why (`notes`); any role that runs on a weak fit
   and why; what is left to fix. Mention that `/agentack roster` shows the fit score of every
   role and `references/strengths.md` the evidence behind it. **Always say that this roster is a
   starting point they can change at any time by asking in plain words**, with one example that
   fits their providers (e.g. "/agentack put the mechanical work on Kiro"). End with the
   shortcuts: `/agentack <task>` · `setup` · `verify` · `roster` · `limits` · `doctor` · `resume`.
   Then carry on with the task if one was given. Do not repeat setup on later calls.

