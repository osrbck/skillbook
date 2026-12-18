#!/usr/bin/env python3
"""Check that every skill in skills/ is well-formed.

  python3 scripts/validate.py

Checks per skill: SKILL.md exists, has YAML frontmatter with `name` equal to the folder name and
a non-empty `description` (at most 1024 characters), `compatibility` if present is at most 500
characters, no plain value holds ": " or " #" (YAML would misread it), the name is
lowercase-hyphenated, SKILL.md is under 24,000 bytes (Antigravity cuts longer ones), the skill's
Markdown calls the program as `"skillbook" <command>` with no `{{...}}` placeholder left, and the
skill is listed in both root READMEs. The template is checked for placeholders too. Exits 1 if
anything fails.
"""

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
NAME_RE = re.compile(r"^[a-z0-9]+(-[a-z0-9]+)*$")
MAX_DESCRIPTION = 1024
MAX_COMPATIBILITY = 500
MAX_SKILL_BYTES = 24000  # Antigravity truncates a preloaded SKILL.md above this
# How a skill calls the program; `skillbook install` writes the installed path in its place.
COMMAND = '"skillbook"'
STRAY_COMMAND_RE = re.compile(re.escape(COMMAND) + r"(?! [a-z])")
REPO_DOCS_RE = re.compile(r"^(README(\..+)?|CHANGELOG|CONTRIBUTING)\.md$")


def frontmatter(text):
    if not text.startswith("---\n"):
        return None
    end = text.find("\n---", 4)
    if end == -1:
        return None
    fields, raw = {}, {}
    for line in text[4:end].splitlines():
        m = re.match(r"^([A-Za-z0-9_-]+):\s*(.*)$", line)
        if m:
            raw[m.group(1)] = m.group(2).strip()
            fields[m.group(1)] = m.group(2).strip().strip('"').strip("'")
    fields["_raw"] = raw
    return fields


def agent_markdown(folder):
    """The Markdown files an agent reads: all of them but the repository's own documents."""
    for p in sorted(folder.rglob("*.md")):
        rel = p.relative_to(folder)
        if len(rel.parts) == 1 and REPO_DOCS_RE.match(rel.name):
            continue
        yield rel, p.read_text(encoding="utf-8")


def call_errors(folder):
    errors = []
    for rel, text in agent_markdown(folder):
        if "{{" in text:
            errors.append("%s has a {{...}} placeholder: call the program as %s <command>" % (rel, COMMAND))
        if STRAY_COMMAND_RE.search(text):
            errors.append("%s has %s not followed by a command; install would replace it" % (rel, COMMAND))
    return errors


def check(skill_dir, readmes):
    errors = []
    name = skill_dir.name
    skill_md = skill_dir / "SKILL.md"
    if not NAME_RE.match(name):
        errors.append("folder name must be lowercase letters, digits and hyphens")
    if not skill_md.is_file():
        return errors + ["missing SKILL.md"]
    fm = frontmatter(skill_md.read_text(encoding="utf-8"))
    if fm is None:
        return errors + ["SKILL.md has no frontmatter (--- ... ---) at the top"]
    if fm.get("name") != name:
        errors.append("frontmatter name %r does not match folder %r" % (fm.get("name"), name))
    desc = fm.get("description", "")
    if not desc:
        errors.append("frontmatter description is empty")
    elif len(desc) > MAX_DESCRIPTION:
        errors.append("description is %d characters (max %d)" % (len(desc), MAX_DESCRIPTION))
    if "compatibility" in fm:
        comp = fm["compatibility"]
        if not 1 <= len(comp) <= MAX_COMPATIBILITY:
            errors.append("compatibility is %d characters (1 to %d)" % (len(comp), MAX_COMPATIBILITY))
    for key, value in fm["_raw"].items():
        if value[:1] not in ('"', "'") and (": " in value or " #" in value):
            errors.append("frontmatter %s holds ': ' or ' #': quote it or reword it" % key)
    size = skill_md.stat().st_size
    if size >= MAX_SKILL_BYTES:
        errors.append("SKILL.md is %d bytes (under %d: Antigravity cuts longer ones); move detail to references/" % (size, MAX_SKILL_BYTES))
    errors += call_errors(skill_dir)
    if not (skill_dir / "README.md").is_file():
        errors.append("missing README.md")
    for readme_name, text in readmes.items():
        if "skills/%s/" % name not in text:
            errors.append("not listed in %s" % readme_name)
    return errors


def main():
    readmes = {p.name: p.read_text(encoding="utf-8") for p in (ROOT / "README.md", ROOT / "README.tr.md") if p.exists()}
    skills = sorted(d for d in (ROOT / "skills").iterdir() if d.is_dir() and not d.name.startswith("."))
    if not skills:
        print("no skills found in skills/")
        return 1
    failed = 0
    for d in skills:
        errors = check(d, readmes)
        if errors:
            failed += 1
            print("FAIL %s" % d.name)
            for e in errors:
                print("     - %s" % e)
        else:
            print("ok   %s" % d.name)
    template = call_errors(ROOT / "template")
    if template:
        failed += 1
        print("FAIL template")
        for e in template:
            print("     - %s" % e)
    print("\n%d skill(s), %d failed" % (len(skills), failed))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
