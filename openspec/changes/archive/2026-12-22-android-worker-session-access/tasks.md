## 1. Restore Android session and device operations

- [x] Reproduce the hidden-session default and verified app-install refusal with focused Go tests.
- [x] Fix the managed Android default and verified Worker-target admission.
- [x] Add negotiated Minion files access and preserve legacy file routing.
- [x] Reconcile the current requirements and execute the package and repository checks.

## Evidence

The focused regressions failed on the v0.35.38 behavior and passed with the candidate. A v0.35.12 source checkout confirms the old Worker map refuses delegated Minion files and the old pull arguments require a session. The local Go tests exercise routing, authorization and file bytes. Actual Android installation and live access through the user's Worker require a separate deployment and device check.
