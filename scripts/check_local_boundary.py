#!/usr/bin/env python3
"""Enforce the local-ext boundary on top of the pinned upstream base.

Usage:
  python3 scripts/check_local_boundary.py [--base <ref>] [--staged]

All git invocations use argv lists (no shell) and `-c core.quotepath=false` so
Chinese paths are not octal-escaped on Windows Git Bash.
"""
from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
UPSTREAM_BASE_FILE = "ext/UPSTREAM_BASE"

PROTECTED_PATHS = (
    "relaykit",
    "pluginkit",
    "tokenkit",
    "plugins/tasks",
    "plugins/embed.go",
)

ALLOWED_PREFIXES = (
    "ext/",
    "plugins/ext/",
    "scripts/ext-cutover/",
    "docs/二开功能梳理/",
    "web/src/features/local-ext/",
)

ALLOWED_EXACT = {
    "ext/UPSTREAM_BASE",
    "scripts/check-local-boundary.sh",
    "scripts/check_local_boundary.py",
    "scripts/local-ext-i18n-sync.mjs",
    ".githooks/pre-commit",
    "Dockerfile",
    ".dockerignore",
    ".github/workflows/local-boundary.yml",
    "docker-compose.yml",
    ".gitignore",
    "AGENTS.md",
    "web/src/lib/local-ext-nav.ts",
    "web/scripts/local-ext-translations.json",
    "web/src/routeTree.gen.ts",
}

ALLOWED_ROUTES = {
    "web/src/routes/_authenticated/code-center/index.tsx",
    "web/src/routes/_authenticated/code-center/redemptions.tsx",
    "web/src/routes/_authenticated/code-center/subscription-plans.tsx",
    "web/src/routes/_authenticated/code-publication/index.tsx",
    "web/src/routes/_authenticated/registration-codes/index.tsx",
    "web/src/routes/_authenticated/subscription-codes/index.tsx",
    "web/src/routes/_authenticated/order-claim/index.tsx",
    "web/src/routes/_authenticated/order-claim-admin/index.tsx",
    "web/src/routes/_authenticated/billing-guard/index.tsx",
    "web/src/routes/_authenticated/welfare.tsx",
    "web/src/routes/_authenticated/lottery.tsx",
    "web/src/routes/_authenticated/token-usage/index.tsx",
    "web/src/routes/_authenticated/chat-logs/index.tsx",
    "web/src/routes/refund-policy.tsx",
    "web/src/routes/service-specific-terms.tsx",
    "web/src/routes/usage-policy.tsx",
}

LOCALE_FILES = {
    f"web/src/i18n/locales/{lang}.json"
    for lang in ("en", "zh", "zh-TW", "fr", "ru", "ja", "vi")
}

# Modified upstream files allowed to carry LOCAL-HOOK lines. Limits follow
# docs/二开功能梳理/25d §4.1 and 25e §4 (net added lines, deletions).
LOCAL_HOOK_FILES = {
    "main.go": {"max_added": 12, "max_deletions": 0, "tags": {"main_init"}},
    "router/main.go": {"max_added": 2, "max_deletions": 0, "tags": {"top_routes"}},
    "router/api-router.go": {"max_added": 2, "max_deletions": 0, "tags": {"api_routes"}},
    "controller/user.go": {"max_added": 8, "max_deletions": 0, "tags": {"register_gate"}},
    "model/channel_cache.go": {"max_added": 6, "max_deletions": 0, "tags": {"route_filter"}},
    "model/ability.go": {"max_added": 5, "max_deletions": 0, "tags": {"route_filter_db"}},
    "service/relay_error.go": {"max_added": 5, "max_deletions": 0, "tags": {"cooldown_on_error"}},
    "service/http_client.go": {"max_added": 5, "max_deletions": 0, "tags": {"egress_proxy"}},
    "relay/channel/api_request.go": {"max_added": 2, "max_deletions": 0, "tags": {"egress_proxy"}},
    "service/task_polling.go": {"max_added": 4, "max_deletions": 0, "tags": {"egress_proxy"}},
    "model/subscription.go": {"max_added": 24, "max_deletions": 0, "tags": {"sub_downgrade"}},
    "model/redemption.go": {"max_added": 11, "max_deletions": 0, "tags": {"code_redeem"}},
    "model/checkin.go": {"max_added": 6, "max_deletions": 0, "tags": {"checkin_do", "checkin_status"}},
    "model/token.go": {"max_added": 8, "max_deletions": 0, "tags": {"token_quota_boundary"}},
    "model/quota_settlement.go": {"max_added": 8, "max_deletions": 0, "tags": {"token_quota_boundary"}},
    "web/src/hooks/use-sidebar-data.ts": {"max_added": 10, "max_deletions": 1, "tags": {"fe_sidebar"}},
    "web/src/features/wallet/hooks/use-redemption.ts": {"max_added": 20, "max_deletions": 12, "tags": {"fe_wallet_redeem"}},
    "web/src/features/auth/sign-up/components/sign-up-form.tsx": {"max_added": 15, "max_deletions": 0, "tags": {"fe_signup_registration_code"}},
    "web/src/features/auth/types.ts": {"max_added": 2, "max_deletions": 0, "tags": {"fe_signup_registration_code"}},
    "web/src/components/layout/components/footer.tsx": {"max_added": 8, "max_deletions": 0, "tags": {"fe_footer_legal"}},
    "web/src/features/system-settings/operations/section-registry.tsx": {"max_added": 4, "max_deletions": 0, "tags": {"fe_settings_sections"}},
    "web/src/features/system-settings/billing/section-registry.tsx": {"max_added": 4, "max_deletions": 0, "tags": {"fe_settings_sections"}},
    "web/src/features/system-settings/auth/section-registry.tsx": {"max_added": 4, "max_deletions": 0, "tags": {"fe_settings_sections"}},
    "web/src/features/system-settings/security/section-registry.tsx": {"max_added": 4, "max_deletions": 0, "tags": {"fe_settings_sections"}},
    "web/src/features/channels/components/drawers/channel-mutate-drawer.tsx": {"max_added": 8, "max_deletions": 0, "tags": {"fe_channel_drawer_ext"}},
}

HOOK_RE = re.compile(r"LOCAL-HOOK:\s*([a-z0-9_]+)")
IMPORT_RE = re.compile(r'^(import\b|"[\w./@-]+"$|[\w.]+\s+"[\w./@-]+"$|\)$|\($)')


def git(args: list[str], check: bool = False) -> subprocess.CompletedProcess[bytes]:
    cmd = ["git", "-c", "core.quotepath=false", *args]
    proc = subprocess.run(cmd, cwd=ROOT, capture_output=True)
    if check and proc.returncode != 0:
        raise RuntimeError(proc.stderr.decode("utf-8", "replace"))
    return proc


def decode(data: bytes) -> str:
    return data.decode("utf-8", "replace")


def read_base_file(base: str, path: str) -> str | None:
    proc = git(["show", f"{base}:{path}"])
    if proc.returncode != 0:
        return None
    return decode(proc.stdout)


def read_target_file(path: str, staged: bool) -> str | None:
    if staged:
        proc = git(["show", f":{path}"])
        if proc.returncode != 0:
            return None
        return decode(proc.stdout)
    target = ROOT / path
    if not target.exists():
        return None
    return target.read_text(encoding="utf-8", errors="replace")


def diff_name_status(base: str, staged: bool) -> list[tuple[str, str, str]]:
    args = ["diff", "--name-status", "-z"]
    if staged:
        args.append("--cached")
    args.append(base)
    proc = git(args)
    if proc.returncode != 0:
        raise RuntimeError(decode(proc.stderr))
    tokens = proc.stdout.split(b"\0")
    entries: list[tuple[str, str, str]] = []
    i = 0
    while i < len(tokens):
        status = tokens[i].decode("ascii", "replace")
        if not status:
            i += 1
            continue
        if status[0] in ("R", "C"):
            old = tokens[i + 1].decode("utf-8", "replace")
            new = tokens[i + 2].decode("utf-8", "replace")
            entries.append((status[0], old, new))
            i += 3
        else:
            path = tokens[i + 1].decode("utf-8", "replace")
            entries.append((status[0], path, path))
            i += 2
    return entries


def diff_text(base: str, staged: bool, path: str) -> str:
    args = ["diff", "-U0"]
    if staged:
        args.append("--cached")
    args.extend([base, "--", path])
    return decode(git(args).stdout)


def is_import_or_blank(line: str) -> bool:
    stripped = line.strip()
    if not stripped:
        return True
    return bool(IMPORT_RE.match(stripped))


def is_comment_only(line: str) -> bool:
    stripped = line.strip()
    return stripped.startswith("//") or stripped.startswith("/*") or stripped.startswith("*") or stripped.startswith("{/*")


def check_hook_file(path: str, config: dict, base: str, staged: bool) -> list[str]:
    errors: list[str] = []
    patch = diff_text(base, staged, path)
    if not patch.strip():
        return errors
    new_lines = (read_target_file(path, staged) or "").splitlines()
    hunks = []
    current = None
    for raw in patch.splitlines():
        if raw.startswith("@@"):
            match = re.match(r"@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@", raw)
            if not match:
                continue
            current = {
                "new_start": int(match.group(3)),
                "new_count": int(match.group(4) or "1"),
                "added": [],
                "deleted": [],
            }
            hunks.append(current)
        elif current is not None:
            if raw.startswith("+") and not raw.startswith("+++"):
                current["added"].append(raw[1:])
            elif raw.startswith("-") and not raw.startswith("---"):
                current["deleted"].append(raw[1:])

    added_total = 0
    deleted_total = 0
    for hunk in hunks:
        added_total += len(hunk["added"])
        deleted_total += len(hunk["deleted"])
        code_added = [line for line in hunk["added"] if not is_import_or_blank(line) and not is_comment_only(line)]
        if not code_added:
            continue
        start = max(1, hunk["new_start"] - 3)
        end = min(len(new_lines), hunk["new_start"] + max(hunk["new_count"], 1) + 3)
        window = "\n".join(new_lines[start - 1 : end])
        tags = set(HOOK_RE.findall(window))
        if not tags:
            errors.append(f"{path}: added hunk at line {hunk['new_start']} lacks LOCAL-HOOK marker")
        elif config["tags"] and not (tags & config["tags"]):
            errors.append(
                f"{path}: hunk at line {hunk['new_start']} uses LOCAL-HOOK {sorted(tags)}, expected {sorted(config['tags'])}"
            )
    if added_total > config["max_added"]:
        errors.append(f"{path}: net added lines {added_total} exceeds limit {config['max_added']}")
    if deleted_total > config["max_deletions"]:
        errors.append(f"{path}: deleted upstream lines {deleted_total} exceeds limit {config['max_deletions']}")
    return errors


def check_locale_file(path: str, base: str, staged: bool) -> list[str]:
    errors: list[str] = []
    old_text = read_base_file(base, path)
    new_text = read_target_file(path, staged)
    if old_text is None or new_text is None:
        return errors
    try:
        old = json.loads(old_text)
        new = json.loads(new_text)
    except json.JSONDecodeError as exc:
        return [f"{path}: invalid JSON ({exc})"]
    if not isinstance(old, dict) or not isinstance(new, dict):
        return [f"{path}: locale root must be an object"]
    for key, value in old.items():
        if key not in new:
            errors.append(f"{path}: removed upstream i18n key {key!r}")
        elif key == "translation" and isinstance(value, dict):
            new_translation = new.get(key)
            if not isinstance(new_translation, dict):
                errors.append(f"{path}: changed upstream i18n value for key {key!r}")
                continue
            for leaf_key, leaf_value in value.items():
                if leaf_key not in new_translation:
                    errors.append(f"{path}: removed upstream i18n key {leaf_key!r}")
                elif new_translation[leaf_key] != leaf_value:
                    errors.append(f"{path}: changed upstream i18n value for key {leaf_key!r}")
        elif new[key] != value:
            errors.append(f"{path}: changed upstream i18n value for key {key!r}")
    return errors


def is_allowed_path(path: str) -> bool:
    if path in ALLOWED_EXACT or path in ALLOWED_ROUTES or path in LOCALE_FILES or path in LOCAL_HOOK_FILES:
        return True
    if path.startswith("plugins/ext_") and path.endswith("_test.go"):
        return True
    return any(path.startswith(prefix) for prefix in ALLOWED_PREFIXES)


def category(path: str) -> str:
    if path.startswith("ext/"):
        return "ext"
    if path.startswith("plugins/ext/") or (path.startswith("plugins/ext_") and path.endswith("_test.go")):
        return "plugins_ext"
    if path.startswith("scripts/") or path == ".githooks/pre-commit":
        return "scripts"
    if path.startswith("docs/"):
        return "docs"
    if path.startswith("web/src/features/local-ext/") or path in ALLOWED_ROUTES or path == "web/src/lib/local-ext-nav.ts":
        return "web_local_ext"
    if path in LOCALE_FILES:
        return "web_i18n"
    if path == "web/src/routeTree.gen.ts":
        return "web_generated"
    if path in LOCAL_HOOK_FILES:
        return "hooks"
    if path in (".dockerignore", ".github/workflows/local-boundary.yml"):
        return "config"
    return "config"


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", default="")
    parser.add_argument("--staged", action="store_true")
    args = parser.parse_args()

    base = args.base.strip()
    if not base:
        base_file = ROOT / UPSTREAM_BASE_FILE
        if not base_file.exists():
            print(f"FAIL: {UPSTREAM_BASE_FILE} not found", file=sys.stderr)
            return 1
        base = base_file.read_text(encoding="utf-8").strip()
    if not base:
        print("FAIL: empty upstream base", file=sys.stderr)
        return 1

    errors: list[str] = []
    entries = diff_name_status(base, args.staged)
    counts: dict[str, int] = {}
    hook_lines = 0

    for status, old_path, path in entries:
        if status in ("D", "R"):
            errors.append(f"{path}: upstream file deletion/rename is not allowed")
            continue
        if status not in ("M", "A"):
            errors.append(f"{path}: unsupported diff status {status}")
            continue
        if not is_allowed_path(path):
            errors.append(f"{path}: {'modified' if status == 'M' else 'added'} path is outside the whitelist")
            continue
        counts[category(path)] = counts.get(category(path), 0) + 1

        if path in LOCAL_HOOK_FILES:
            hook_errors = check_hook_file(path, LOCAL_HOOK_FILES[path], base, args.staged)
            errors.extend(hook_errors)
            new_text = read_target_file(path, args.staged) or ""
            hook_lines += len(HOOK_RE.findall(new_text))
        if path in LOCALE_FILES:
            errors.extend(check_locale_file(path, base, args.staged))

        if path == "Dockerfile":
            content = read_target_file(path, args.staged) or ""
            if "web/default" in content or "web/classic" in content or "npm ci" in content:
                errors.append("Dockerfile: must not reference web/default, web/classic, or npm ci")
        if path == "go.mod":
            content = read_target_file(path, args.staged) or ""
            if not re.search(r"^module github\.com/QuantumNous/new-api\s*$", content, re.M):
                errors.append("go.mod: module path must remain github.com/QuantumNous/new-api")

        patch = diff_text(base, args.staged, path)
        for raw in patch.splitlines():
            if raw.startswith("-") and not raw.startswith("---") and "Copyright (C)" in raw:
                errors.append(f"{path}: removal of protected copyright header")
                break

    for protected in PROTECTED_PATHS:
        diff_args = ["diff", "--quiet"]
        if args.staged:
            diff_args.append("--cached")
        diff_args.extend([base, "--", protected])
        if git(diff_args).returncode != 0:
            errors.append(f"{protected}: protected upstream path has local changes")

    tracked = git(["ls-files", "--", "web/default", "web/classic"]).stdout.decode("utf-8", "replace").strip()
    if tracked:
        errors.append("web/default or web/classic is still tracked by git")

    if errors:
        print("FAIL: local boundary check failed", file=sys.stderr)
        for error in errors:
            print(f"  - {error}", file=sys.stderr)
        return 1

    summary = ", ".join(f"{name}={count}" for name, count in sorted(counts.items())) or "no local changes"
    print(f"PASS: base={base} files=({summary}) local_hook_lines={hook_lines}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
