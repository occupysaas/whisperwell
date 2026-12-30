#!/usr/bin/env python3
"""Creates one GitHub issue for each roadmap item. Previews unless --create is given."""
import json, pathlib, re, subprocess, sys

paths = pathlib.Path(__file__).resolve().parent / "docs" / "paths"


def gh(*args, stdin=None):
    done = subprocess.run(["gh", *args], input=stdin, capture_output=True, text=True)
    if done.returncode:
        raise SystemExit(f"gh {' '.join(args[:3])} failed: {done.stderr.strip()}")
    return done.stdout.strip()


def main():
    args = [a for a in sys.argv[1:] if a != "--create"]
    if len(args) != 1 or not re.fullmatch(r"[\w.-]+/[\w.-]+", args[0]):
        raise SystemExit("usage: create_issues.py OWNER/REPO [--create]")
    repo, create = args[0], "--create" in sys.argv
    items = json.loads((paths / "items.json").read_text())
    if not create:
        for i in items:
            print(f"{i['title']}  [{', '.join(i['labels'])}]  needs: {', '.join(i['needs']) or 'nothing'}")
        print(f"\n{len(items)} issues. Nothing was created. Add --create to make them in {repo}.")
        return

    for name, color, text in (("path", "1d76db", "Roadmap item"), ("claimed", "fbca04", "Confirmed by the maintainer"), ("maintainer-only", "b60205", "Only the maintainer works on this")):
        gh("label", "create", name, "-R", repo, "--color", color, "--description", text, "--force")
    found = {i["title"]: i["number"] for i in json.loads(gh("issue", "list", "-R", repo, "--label", "path", "--state", "all", "--limit", "500", "--json", "number,title"))}
    number, new = {}, set()
    for i in items:  # every item is listed after what it needs, or gets its text in the second pass
        if i["title"] in found:
            number[i["id"]] = found[i["title"]]
            continue
        url = gh("issue", "create", "-R", repo, "--title", i["title"], "--body", "Being filled in.", *[x for l in i["labels"] for x in ("--label", l)])
        number[i["id"]] = int(url.rsplit("/", 1)[1])
        new.add(i["id"])
        print("created", url)

    def fill(text):
        text = re.sub(r"\{\{issue:(\w+)\}\}", lambda m: f"[#{number[m[1]]}](https://github.com/{repo}/issues/{number[m[1]]})", text)
        return re.sub(r"\{\{ref:(\w+)\}\}", lambda m: f"#{number[m[1]]}", text)

    for f in paths.glob("*.md"):
        f.write_text(fill(f.read_text()))
    for i in items:
        needs = ", ".join(f"#{number[n]} ({n})" for n in i["needs"]) or "nothing"
        body = f"**Needs:** {needs}\n\n**Brief:** https://github.com/{repo}/blob/HEAD/docs/paths/{i['slug']}.md\n\nTo take this item, comment `claiming`. The [roadmap](https://github.com/{repo}/blob/HEAD/docs/paths/README.md#claiming) has the rules."
        gh("issue", "edit", str(number[i["id"]]), "-R", repo, "--body-file", "-", stdin=body)
        if i["id"] not in new:
            continue
        for n in i["needs"]:
            blocker = gh("api", f"repos/{repo}/issues/{number[n]}", "--jq", ".id")
            link = subprocess.run(["gh", "api", "-X", "POST", f"repos/{repo}/issues/{number[i['id']]}/dependencies/blocked_by", "-F", f"issue_id={blocker}"], capture_output=True, text=True)
            if link.returncode:
                print(f"couldn't mark {i['id']} as blocked by {n}. The issue text still says it.")
    print(f"\nDone: {len(new)} created, {len(items) - len(new)} already there. Commit docs/paths.")


main()
