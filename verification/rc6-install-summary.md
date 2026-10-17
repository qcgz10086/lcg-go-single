# rc6 installer verification

Changes are limited to `install.sh`, `tests/test_install.py`, and installer evidence named `verification/rc6-install-*`.

- Active upgrades capture the original startup flag, arm the rollback trap, disable proxy startup, stop/recover the old proxy, then perform dependency operations. Both `upgrade-enable yes` and `upgrade-enable no` run with startup disabled. The installer keeps it disabled throughout the pending 180-second confirmation state. Confirmation alone applies the original target flag. Inactive upgrades restore their original startup flag normally.
- Dependency/repository operations retain their original commands and arguments, but now run after recovery with rollback armed. A first install can install an absent backend without trying to recover an undefined proxy service. Dependency failures enter rollback; upgrade failures restore the old manager/configuration/service definitions and original active/startup/watchdog/timer state.
- Installer comment and completion text now name rc6. All generated systemd/OpenRC service bodies remain byte-for-byte unchanged. The production root check is unchanged.
- Every test invokes fake `id -u` returning 0 by default. The test PATH contains fake package/network/service commands and symlinks to the small set of local file utilities; it cannot fall through to host package/service commands or a host sing-box. All absolute installer configuration paths point to a private temporary root. The Go manager is stubbed at its command boundary, not built or executed.
- Failure tests require the intended injected checkpoint, the `rollback_install` diagnostic, and (on upgrades) a recover invocation after the checkpoint. They also compare original file bytes, including a distinguishable old-manager marker, and service flags. Three forced preflight failures (fake UID 1235) must be rejected by those rollback assertions, showing only `id -u` was called and no rollback marker occurred.

## Results

| Command / experiment | Result |
| --- | --- |
| New regression suite against unchanged rc5 installer | Expected red: 13 test methods, 25 failing subcases, no errors; `rc6-install-red.log` |
| Baseline rc5 tests with test-only `id` reporting UID 1235 | Reproduces 13 failures while all three original rollback methods incorrectly pass; `rc6-install-preflight-baseline.log` |
| `python3 -m unittest -v tests.test_install` | PASS: 13 methods in 25.145 s; `rc6-install-green.log` |
| `python3 -m unittest discover -s tests -v` | PASS: complete Python suite, 13 methods in 27.389 s; `rc6-install-full-python.log` |
| `sh -n install.sh` | PASS; `rc6-install-syntax.log` |
| `sh -n tests/vm_acceptance.sh` | PASS; `rc6-install-syntax.log` |
| `python3 -m py_compile tests/test_install.py` | PASS; `rc6-install-syntax.log` |
| Compare generated service bodies and package/network command inventory to rc5 | Unchanged; production root check retained |

The 13 methods contain **36 installer executions**: the original 19 scenarios, two additional inactive/no-startup flag combinations, two watchdog failure cases, three preflight negative cases, two package-order cases, four upgrade dependency failures, two missing-backend first installs, and two first-install dependency failures. Four active-upgrade scenarios additionally run the stubbed `confirm` command. Of the 36 installer executions, 33 use fake UID 0 and three deliberately report fake UID 1235.

Injected error paths cover doctor on Debian/Alpine, watchdog start/restart on Debian/Alpine, legacy timer rollback, Debian apt update/install and signing-key fetch, Alpine package installation, and first-install dependency failure before a service exists. The package stubs reject calls while the old proxy is active or before it has recovered, so successful ordering cases also prove the dependency commands use the recovered native state.

## UID and remaining limits

Actual execution used UID/EUID/GID 0. This container maps only UID 0 (`/proc/self/uid_map`: `0 0 1`). `setpriv --reuid=65534 --regid=65534 --clear-groups id` fails with `setresuid failed: Invalid argument`, exit 127. **Actual non-root execution is unavailable in this environment and is not claimed.** The portable fake-root path and early-root rejection negative cases are verified; see `rc6-install-uid.log`.

No real packages were installed, no network request was made, and no host service or host configuration was changed. These tests verify installer orchestration with a stubbed Go-manager boundary. They do not claim real systemd/OpenRC, kernel TUN/nftables, external package repositories, real reboot behavior, or 180 seconds of wall-clock waiting. Package-manager changes and repository/key files remain outside the existing managed-file rollback scope. Missing recovery dependencies on a damaged prior installation may still prevent cleanup; the existing failure branch retains recovery data/backups rather than restoring service files over failed cleanup. Real VM/VPS acceptance remains necessary.
