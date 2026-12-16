#!/usr/bin/env python3
"""Fail when a workflow job writes Cloud Run services or jobs without holding the Cloud Run write lock.

A job writes when a step runs `gcloud run services|jobs update|deploy|replace` (directly, or through a script of
.github/scripts that does). It holds the lock when an earlier step runs `deploy-lock.sh acquire` and a later step
runs `deploy-lock.sh release` under `if: always()`. Reads the workflow text by indentation (standard library only,
so it runs on any runner). Usage: check-deploy-lock.py [workflow.yml ...] (default .github/workflows/*.yml).
Copied from cuesoft-iac scripts/deploy-lock-product; edit it there.
"""
import glob
import os
import re
import sys

WRITE = re.compile(r"gcloud\s+run\s+(services|jobs)\s+(update|deploy|replace)\b|gcloud\s+run\s+deploy\b")
ACQUIRE = re.compile(r"deploy-lock\.sh\s+acquire\b")
RELEASE = re.compile(r"deploy-lock\.sh\s+release\b")
JOB = re.compile(r"^  ([\w-]+):\s*(#.*)?$")
STEP = re.compile(r"^      -\s")
_script_cache = {}


def script_writes(text):
    """True when the step runs a .github/scripts file that itself writes Cloud Run."""
    for name in re.findall(r"\.github/scripts/([\w.-]+)", text):
        path = os.path.join(".github/scripts", name)
        if path not in _script_cache:
            _script_cache[path] = bool(os.path.isfile(path) and WRITE.search(strip(open(path).read())))
        if _script_cache[path]:
            return True
    return False


def strip(text):
    return "\n".join(line for line in text.splitlines() if not line.lstrip().startswith("#"))


def jobs_of(path):
    """{job id: [step text, ...]} read by indentation: jobs at two spaces, steps at `      - `."""
    jobs, current, step, in_jobs = {}, None, None, False
    for line in open(path).read().splitlines():
        if re.match(r"^jobs:\s*$", line):
            in_jobs = True
            continue
        if in_jobs and re.match(r"^\S", line):
            in_jobs = False
        if not in_jobs:
            continue
        match = JOB.match(line)
        if match:
            current, step = match.group(1), None
            jobs[current] = []
            continue
        if current is None:
            continue
        if STEP.match(line):
            step = [line]
            jobs[current].append(step)
        elif step is not None and (line.startswith("        ") or not line.strip()):
            step.append(line)
        else:
            step = None
    return {job: [strip("\n".join(s)) for s in steps] for job, steps in jobs.items()}


def always(text):
    return any(re.sub(r"[\s${}]", "", m) == "always()" for m in re.findall(r"^\s*(?:-\s+)?if:\s*(.+)$", text, re.M))


def check(path):
    problems = []
    for job, steps in jobs_of(path).items():
        writes = [i for i, s in enumerate(steps) if WRITE.search(s) or script_writes(s)]
        if not writes:
            continue
        acquires = [i for i, s in enumerate(steps) if ACQUIRE.search(s)]
        releases = [i for i, s in enumerate(steps) if RELEASE.search(s) and always(s)]
        if not acquires or acquires[0] > writes[0]:
            problems.append(f"{path}: job '{job}' writes Cloud Run before it takes the lock (deploy-lock.sh acquire)")
        auths = [i for i, s in enumerate(steps) if re.search(r"uses:\s*google-github-actions/auth\b", s)]
        late = [i for i, s in enumerate(steps) if re.search(r"uses:\s*actions/checkout\b", s) and "clean: false" not in s]
        if auths and any(i > auths[0] for i in late):
            problems.append(
                f"{path}: job '{job}' checks out after google-github-actions/auth; the checkout's clean deletes the credentials file"
                " (put the checkout first or set `clean: false`)"
            )
        if not releases or releases[-1] < writes[-1]:
            problems.append(f"{path}: job '{job}' does not release the lock after its last write in an `if: always()` step")
    return problems


def main(argv):
    files = argv or sorted(glob.glob(".github/workflows/*.yml") + glob.glob(".github/workflows/*.yaml"))
    problems = [p for f in files for p in check(f)]
    for p in problems:
        print(f"::error::{p}")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
