# rc3 review fixes Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans to implement this plan task by task.

**Goal:** Reject incomplete switch confirmations, revalidate all confirmations, and preserve startup policy after upgrades.

**Architecture:** Keep the single source file and existing journal/alarm protocol. Persist explicit transaction kind and readiness; persist the intended startup flag in both activation journal and active state. Retain recovery records on any failed check.

**Tech Stack:** Go standard library, POSIX shell, Python installer simulation.

**Spec:** Latest independent rc2 review supplied by the user, 2026-10-10.

## Global Constraints

- Debian/systemd and Alpine/OpenRC, static amd64 and arm64, independent 180-second watchdog.
- Fresh SSH handshake remains a human acceptance step; Telegram cannot confirm it.
- Real VM/TUN/nft/SSH acceptance is unavailable in this workspace and must not be claimed.

## Review Focus

- Interrupted switch after API/config/state writes must retain alarm and journal.
- Legacy or incomplete activation journals must require recovery.
- Selector/config/state/host drift must prevent confirmation and preserve records.
- Upgrade confirmation must preserve enabled and disabled startup on both init systems.
- Committed cleanup failures must not undo a completed operation.

### Task 1: Confirmation integrity

**Files:** main.go, main_test.go.
**Interfaces:** beginTransaction(State, string, *bool); enableWithPolicy(string, bool); validateConfirmation(State) error.

- [x] Write TestConfirmRejectsInterruptedSwitch at API/config/state checkpoints and unsupported journal kinds; run and observe rejection tests fail on rc2.
- [x] Write TestPendingConfirmRevalidatesRuntime and TestAlreadyConfirmedRevalidatesRuntime; assert selector/config/inactive/host/route drift errors and pending records retained.
- [x] Create explicit enable/switch/offline/upgrade journal kinds. Mark enable/upgrade ready only after all writes succeed. Apply the common runtime/config/state/host/route checks before startup mutations or cleanup.
- [x] Run targeted tests, then the full Go suite.

### Task 2: Upgrade policy and Telegram confirmation boundary

**Files:** main.go, main_test.go, install.sh, tests/test_install.py, README.md.
**Interfaces:** lcg upgrade-enable yes|no; Telegram control handler rejects /confirm and directs fresh SSH.

- [x] Write TestUpgradeConfirmPreservesBootPolicy for both init systems and both startup flags, using real CLI enable and confirm with OS/network dependencies isolated.
- [x] Extend installer simulation to check the explicit upgrade-enable contract and the flag after subsequent confirmation; observe rc2 failures.
- [x] Persist intended startup in the activation journal/state; restore the previous startup flag on precommit confirmation failure. Installer passes its original flag to upgrade-enable.
- [x] Test Telegram /confirm rejection before changing its handler. Update help and ZIP/tar.gz commands to exact rc3 delivery names.
- [x] Run Go and installer suites.

### Task 3: Review, verification, delivery

**Files:** CHANGELOG-REVIEW.md, verification/*, SHA256SUMS, dist/*.

- [x] Fresh independent review of rc2-to-rc3 changes; reproduce and fix any important findings with tests.
- [x] Run race tests with required real sing-box 1.12.12, vet, installer tests, shell syntax, systemd unit verification, static builds.
- [ ] Write ZIP and tar.gz through closed/fsynced .part files, then atomic rename. Check every manifest entry and every archive member.
- [ ] Save packages, source, README and checksums; download saved packages and verify full byte identity, ZIP central directory/CRC, gzip/tar and extracted manifest.

## Execution record

Native execution authorized by the user's request to apply the review. This is a non-git project; use an unchanged rc2 directory backup for review instead of git scripts or commits. The final ZIP/tar include this plan and test evidence.

Execution: Tasks 1 and 2 complete; full Go race suite 54 PASS / 1 SO_MARK capability SKIP, real core required; installer 7 methods/19 simulated combinations. Independent final review found two Important edges, both verified RED→GREEN and fixed in one pass. Packaging and saved-download verification are recorded with the final delivery.
