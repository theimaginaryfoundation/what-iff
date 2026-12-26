#!/usr/bin/env python3
"""Says in Markdown what a branch changes about the contexts the models are sent.

The contexts are the files in internal/agent/testdata/contexts (docs/context-snapshots.md). This
compares them with the ones at a base commit: which conversations changed, and what the change does
to the tokens sent and to the tokens a prompt cache can reuse.

Usage: context-summary.py BASE [DIR]
"""

import pathlib
import subprocess
import sys

DEFAULT_DIR = "internal/agent/testdata/contexts"


def sizes(text):
    """Reads sizes.txt into {(case, format, request): (tokens, reused)}."""
    out = {}
    for line in text.splitlines():
        cells = line.split()
        if len(cells) == 5 and cells[2].isdigit():
            out[tuple(cells[:3])] = (int(cells[3]), int(cells[4]))
    return out


def case_of(name):
    """first-message.openai.txt -> ("first-message", "openai"), None for a file that is not a case."""
    parts = name.removesuffix(".txt").split(".")
    return tuple(parts) if "/" not in name and len(parts) == 2 else None


def signed(n):
    return f"{n:+,}" if n else "no change"


def spread(deltas):
    low, high = min(deltas), max(deltas)
    return signed(low) if low == high else f"{signed(low)} to {signed(high)}"


def summary(before, after):
    """before and after are {file name: text}. Returns Markdown."""
    if not before:
        return f"**Model contexts:** {sum(1 for n in after if case_of(n))} snapshots, new on this branch.\n"
    changed = sorted(n for n in before.keys() | after.keys() if n != "sizes.txt" and before.get(n) != after.get(n))
    if not changed:
        return "**Model contexts:** no change to what any model is sent.\n"

    cases = [n for n in changed if case_of(n)]
    shared = [n for n in changed if not case_of(n)]
    total = sum(1 for n in after if case_of(n))
    lines = [f"**Model contexts:** {len(cases)} of {total} snapshots changed"
             + (f", and {len(shared)} shared between all of them" if shared else "") + "."]

    was, now = sizes(before.get("sizes.txt", "")), sizes(after.get("sizes.txt", ""))
    both = [k for k in now if k in was]
    if both:
        lines.append("")
        lines.append(f"- Tokens per request: {spread([now[k][0] - was[k][0] for k in both])}")
        # What a prompt cache cannot reuse is what a request costs in full.
        lost = [(now[k][0] - now[k][1]) - (was[k][0] - was[k][1]) for k in both if was[k][1] and int(k[2]) > 1]
        if lost:
            lines.append(f"- Tokens a prompt cache cannot reuse, after the first request: {spread(lost)}")
    lines += ["", "<details><summary>Changed files</summary>", ""]
    for n in changed:
        how = "new" if n not in before else "removed" if n not in after else ""
        lines.append(f"- `{n}`" + (f" ({how})" if how else ""))
    lines += ["", "</details>", "", "The diff of these files is what the models will see. Merging accepts it."]
    return "\n".join(lines) + "\n"


def at_commit(base, directory):
    listed = subprocess.run(["git", "ls-tree", "-r", "--name-only", base, "--", directory + "/"], check=True, capture_output=True, text=True).stdout
    out = {}
    for path in listed.splitlines():
        if path.endswith(".txt"):
            raw = subprocess.run(["git", "show", f"{base}:{path}"], check=True, capture_output=True).stdout
            out[path.removeprefix(directory + "/")] = raw.decode("utf-8")
    return out


def on_disk(directory):
    root = pathlib.Path(directory)
    # read_text turns a Windows checkout's line endings into the ones git stores.
    return {p.relative_to(root).as_posix(): p.read_text(encoding="utf-8") for p in root.rglob("*.txt")}


if __name__ == "__main__":
    if len(sys.argv) not in (2, 3):
        sys.exit(__doc__)
    where = (sys.argv[2] if len(sys.argv) == 3 else DEFAULT_DIR).rstrip("/")
    sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    sys.stdout.write(summary(at_commit(sys.argv[1], where), on_disk(where)))
