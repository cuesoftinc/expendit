#!/usr/bin/env python3
"""Fail (exit 3) when a service reads an environment name that deploy/service-env-reads.json does not list.

cuesoft-iac delivers Doppler values to each Cloud Run service by an allowlist (doppler.names), built from
configs/service-env-reads.json in that repository. A name the code reads but the allowlist lacks is dropped without a
trace the day someone sets it in Doppler (PAYSTACK_CURRENCIES). This check scans the code with the same rules as
cuesoft-iac's scripts/service-env-reads.ts and compares it with the copy of the manifest kept here.

When it fails: add the name to this repo's entry in deploy/service-env-reads.json AND to cuesoft-iac's
configs/service-env-reads.json (bun scripts/service-env-reads.ts <apparule> <expendit> <upstat> --write, then its
doppler.names lists follow; its test fails until they do). The two copies must stay equal for this repo's services.

Run: python3 scripts/check-env-reads.py [--self-test]
"""
import json
import os
import re
import sys
import tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
MANIFEST = os.path.join(ROOT, "deploy", "service-env-reads.json")

# Cloud Run service, code directories, language. Keep in step with cuesoft-iac scripts/service-env-reads.ts SOURCES.
SERVICES = [
    ('expendit-api-common', ['api/common'], 'go'),
    ('expendit-api-statements', ['api/statements/src'], 'node'),
    ('expendit-api-analytics-extract', ['api/analytics'], 'python'),
    ('expendit-api-analytics-compute', ['api/analytics'], 'python'),
]

PLATFORM = {"PORT", "K_SERVICE", "K_REVISION", "CLOUD_RUN_JOB", "GCLOUD_PROJECT", "GCP_PROJECT", "CONTRACT_DIR", "NODE_ENV", "HOME", "PATH"}
LIBRARY = {"GOOGLE_CLOUD_PROJECT"}
# DOPPLER_* names are never delivered to a service (cuesoft-iac validates that), so they are not reads to list.
NAME = r"[A-Z][A-Z0-9_]{2,}"
SKIP_DIRS = {"node_modules", ".git", "tests", "tests_anny", "tests_body3d", "testdata", "vendor"}
EXT = {"go": r"\.go$", "node": r"\.ts$", "python": r"\.py$", "collector": r"otel-collector[^/]*\.ya?ml$"}
TEST_FILE = re.compile(r"(_test\.go|\.test\.ts|\.spec\.ts|^test_.*\.py|_test\.py|conftest\.py)$")
DEV_TOOLS = re.compile(r"/cmd/(seedlocal|mintsession|stripeemulator|paystackemulator|reviewaccount)/")


def files(directory, lang):
    for entry in sorted(os.listdir(directory)):
        if entry in SKIP_DIRS:
            continue
        path = os.path.join(directory, entry)
        if os.path.isdir(path):
            yield from files(path, lang)
        elif re.search(EXT[lang], entry) and not TEST_FILE.search(entry) and not DEV_TOOLS.search(path):
            yield path


def names_in(source, lang):
    found = set()

    def add(pattern):
        found.update(re.findall(pattern, source))

    if lang == "go":
        add(r'(?:Getenv|LookupEnv|[Nn]eed|[Oo]r|[Ee]nv[A-Za-z]*|[Gg]et[A-Za-z]*)\(\s*"(%s)"' % NAME)
    elif lang == "node":
        add(r"\benv\.(%s)\b" % NAME)
        add(r"\benv\[\s*[\"'](%s)[\"']" % NAME)
        add(r"\b[a-zA-Z]+\(\s*(?:env,\s*)?[\"'](%s)[\"']" % NAME)
    elif lang == "python":
        add(r"(?:environ(?:\.get)?|getenv)\(\s*[\"'](%s)[\"']" % NAME)
        add(r"environ\[\s*[\"'](%s)[\"']" % NAME)
        for choices in re.findall(r"AliasChoices\(([^)]*)\)", source):
            found.update(re.findall(r"[\"'](%s)[\"']" % NAME, choices))
        add(r"(?:env_name|alias|validation_alias)\s*=\s*[\"'](%s)[\"']" % NAME)
        for cls in re.split(r"^class ", source, flags=re.M):
            if "BaseSettings" in cls.split("\n")[0]:
                found.update(m.upper() for m in re.findall(r"^    ([a-z][a-z0-9_]{2,})\s*:", cls, flags=re.M))
    else:
        add(r"\$\{env:(%s)" % NAME)
    return found


def scan(root):
    out = {}
    for service, dirs, lang in SERVICES:
        names = set(LIBRARY)
        for directory in dirs:
            base = os.path.join(root, directory)
            if os.path.isdir(base):
                for path in files(base, lang):
                    with open(path, encoding="utf-8", errors="replace") as handle:
                        names |= names_in(handle.read(), lang)
        out[service] = sorted(n for n in names if n not in PLATFORM and not n.startswith("DOPPLER_"))
    return out


def missing(root):
    with open(MANIFEST, encoding="utf-8") as handle:
        manifest = json.load(handle)
    return {s: sorted(set(r) - set(manifest.get(s, []))) for s, r in scan(root).items() if set(r) - set(manifest.get(s, []))}


def self_test():
    """Plant a new env read in a copy of one service's tree and require the check to see it."""
    service, dirs, lang = SERVICES[0]
    planted = {"go": 'x := os.Getenv("PLANTED_ENV_READ")\n', "node": "const x = env.PLANTED_ENV_READ;\n",
               "python": 'x = os.environ.get("PLANTED_ENV_READ")\n', "collector": "k: ${env:PLANTED_ENV_READ}\n"}[lang]
    with tempfile.TemporaryDirectory() as tmp:
        target = os.path.join(tmp, dirs[0])
        os.makedirs(target)
        suffix = {"go": "planted.go", "node": "planted.ts", "python": "planted.py", "collector": "otel-collector.yaml"}[lang]
        with open(os.path.join(target, suffix), "w", encoding="utf-8") as handle:
            handle.write(planted)
        if "PLANTED_ENV_READ" not in missing(tmp).get(service, []):
            print("self-test: a planted env read was not reported", file=sys.stderr)
            return 1
    if missing(ROOT):
        print("self-test: the tree itself reads unlisted names", file=sys.stderr)
        return 1
    print("self-test ok")
    return 0


def main():
    if "--self-test" in sys.argv:
        return self_test()
    gaps = missing(ROOT)
    for service, names in gaps.items():
        print(f"{service} reads {', '.join(names)} that deploy/service-env-reads.json does not list", file=sys.stderr)
    if gaps:
        print("Add the names here and to cuesoft-iac configs/service-env-reads.json (see this script's header).", file=sys.stderr)
        return 3
    print("every env name the services read is in deploy/service-env-reads.json")
    return 0


if __name__ == "__main__":
    sys.exit(main())
