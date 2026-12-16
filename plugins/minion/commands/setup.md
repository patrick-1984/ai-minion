---
description: Set this machine up for Minion - detect an installed minion, or install it, then start a Worker and join it to a Hub with an invitation code or a sign-in (asks before every change)
argument-hint: "[hub URL]"
---

Set this machine up as a Minion Worker, following the minion skill (the same guide as `minion llm-help`).
Hub URL from the user, if given: $ARGUMENTS

1. Detect first and report what you find: run `minion version` and `minion worker status`. If minion is installed
   and the Worker is already paired and connected, say so and stop: nothing to set up; offer the next steps
   (sharing in the Hub, MCP, becoming a Minion master).
2. If minion is missing, show the one-line install command for this platform and run it only after the user
   agrees.
3. If no Hub URL was given, ask for it (or offer Solo mode without a Hub).
4. Ask the user for an invitation code: in the Hub they open Workers > Add worker > Invite with a code, which
   shows the code (`MN-XXXX-XXXX`) and the one line to run here. Offer that they run the line themselves; the
   code is a secret until it is used. Without a code the Worker can register by a sign-in at the Hub's identity
   provider instead (`--register` in place of `--code <code>`). A user without a Hub account can get a code by
   signing in on the Hub's page `<hub URL>/register`; it is used like an invitation code.
5. Ask whether the Worker should run as a service or in the foreground of a terminal, then run
   `minion worker up --share-existing none --server <hub URL> --code <code>` (add `--foreground` for the
   terminal case; on Linux a system service needs sudo; ask before using sudo). It prints that the Worker is
   registered and waits for approval: tell the user to approve it on the Hub's Workers page after comparing the
   Worker fingerprint (`minion worker status` shows it). With `--register` it shows the address to sign in at and
   a sign-in code (also in `minion worker status`), then the account and a confirmation code: give them to the
   user, who signs in and approves under Registration requests in the Hub (an admin with a click, the user their
   own request with the confirmation code); never sign in or approve for them. A code from `/register` leads to
   the account and a confirmation code in the same way.
6. Wait for the user, then run `minion worker status` again and report: joined to which Hub, connected, share mode.
   Explain that terminal sessions are unshared until they choose on the Worker's Sharing page. A current Worker on a
   Hub with a supported monitoring policy reports available usage metadata from shared and unshared sessions after
   approval. Sharing and grants still govern all terminal access. `minion worker config usage` shows the enrollment
   and monitoring status. With their consent, run `minion worker config unset share_existing` so their Hub sharing
   choice survives restarts.
7. Reaching sessions on other Workers (also as an agent that coordinates whole Workers) needs a grant that a
   person adds in the Hub (Access > Add access); tell the user where, do not try to grant it yourself.
