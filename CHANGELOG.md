# Changelog

## v0.35.48

- The table **Subscription accounts** on the Usage overview has a small chart of the **last 3 hours** in every allowance, between Reset and Pace. A peak of the line is use within five minutes, a flat line is no change, dots were not checked. In the rows for all models the grey shape behind the line is the API price of the Claude Code work your sessions reported: providers report whole percentages only, so the line can rest while work goes on. The cards below the table stay. On wide screens Last checked moves below the harness to make room.
- This release updates the Hub image only. Workers stay on v0.35.46.

## v0.35.47

- On the Usage overview the table **Subscription accounts** now comes first and the charts of the **last 3 hours** follow below it.
- This release updates the Hub image only. Workers stay on v0.35.46.

## v0.35.46

- **Keep context small** now also clears a managed Claude Code session whose conversation was opened again, for example after Minion updated Claude Code there. The Worker took every conversation without a turn since the start of its process for a new one and reported "Already a new conversation. Nothing to clear", although it still held everything said before. Only a conversation that a clear began counts as new now. A session that was just reopened is cleared once it has been left alone for an hour.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.45

- A managed Claude Code session whose monitoring was stopped over an unconfirmed restart and then taken up again has its context cleared again. The Hub brought its quota checks and updates back, but not the time of the next `/clear`, so **Keep context small** was on and never did anything. The Hub now restores a missing time by itself; the Worker still clears only an idle session, and never sooner than 12 hours after the last clear.
- This release updates the Hub image only. Workers stay on v0.35.43.

## v0.35.44

- Subscription monitors no longer say "unchanged since" with a wrong date when another of your Workers reads the limits of the account. The date is now the one of the measurement in the last answer; until now it was the last reading by the Worker of the monitored session, although the limits had moved since. The limits themselves and the last 3 hours on the overview were right.
- For API clients: monitors carry `limits_measured`.
- This release updates the Hub image only. Workers stay on v0.35.43.

## v0.35.43

- The Usage overview shows the **last 3 hours** of every subscription account, in steps of five minutes: how the used share of each allowance moved, on a scale that makes a single point visible, and below it a mark for every step that tells "moved", "checked, no change" and "not checked" apart. For Claude Code accounts a further row adds up the estimated API price of the work your sessions reported; it moves within minutes, while a provider reports whole percentages only. The chart fills from the moment the Hub is updated.
- The short message that refreshes an allowance now also works for Claude Team accounts. The Worker refused it because Claude Code keeps a file for the settings of the organization there, even when the organization has set nothing. When there are such settings, still no message is sent, and Monitor Details say so. Enterprise accounts are only read, as before.
- A monitor whose limits can be read without a message no longer shows **Haiku check skipped** only because the message itself could not be verified.
- **Limits read** in the list of Subscription monitors is the time of the last answer, also when the limits had not changed. Until now it showed the last change, which could be days old although the limits were read every few minutes.
- For API clients: `usage_list` of the accounts takes `recent` and then returns these hours with each subscription account; monitors carry `limits_checked`.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.42

- Usage shows the latest measurement of an allowance, also when it is lower. Until now the highest used percentage counted until the next reset, so a provider's correction or an early reset stayed hidden: a page could show 69% available while the account itself said 21% used. A reading taken from the provider's own answer now carries the time it was measured, wins over what a session still displays, and is replaced as soon as something clearly newer arrives.
- A managed subscription session keeps being checked after it is restarted. The Hub now remembers the terminal, account and conversation of the selected session: when its program is replaced there, monitoring moves to the new one; when the session is closed, it waits for it for up to a day; after a restart of the host it follows only the same conversation. Until now such a selection ended with "Session changed" and nothing was read, cleared or updated any more. A selection that had already ended needs one press of **Resume managing**.
- The short message that refreshes an allowance no longer depends on what the console shows. A separate process sends it and nothing is typed into the session, so an idle session with a dimmed suggestion in its editor, an attached person or a reply with new fields no longer blocks it. It is still sent only when the limits cannot be read otherwise.
- One refusal or one unclear result no longer stops the schedule of a managed session: an update that found the session changed is checked again every hour, and an unconfirmed `/clear` is due again after 12 hours. `/clear` now also reaches a session that has reported nothing for more than an hour. It is not typed when the record of the conversation is missing or cannot be read, unless the conversation was never used.
- Managed Claude Code sessions are updated when their editor shows only Claude Code's own suggestion. They come back in the permission mode, model and effort the session shows and in the profile it was started with; when that cannot be guaranteed, the session keeps running and Monitor Details say what it waits for. A restart Claude Code made by itself is confirmed at once instead of staying "not confirmed yet".
- A lost connection between the Hub and a Worker in the middle of an update, or a harness that takes up to half a minute to leave, no longer leaves a session at its shell. A session whose shell also runs a background job is updated once that job has ended.
- When another profile of the same account has an expired or hanging login, the limits are read from the one that works. A profile that was signed in again is no longer shown as signed out.
- Managed Codex sessions are updated when the empty editor shows any of Codex's hints, also after `/new`, `/clear` or `/resume`; the conversation Codex holds now is the one that is resumed, also when its terminal was started for an earlier one. A dedicated Codex reader that stopped answering is started again, a finished process no longer blocks its update, and a start by the shell whose confirmation was lost is confirmed later. Codex typed into a shell other than bash or zsh is not restarted, and Monitor Details say so.
- The Subscription monitors list shows for every session when its limits were last read and what it waits for.
- The display name of an account is the same for everyone who can see the account, on every Usage page, in the monitors and in the API. Only the person who set up the account, the owner of the Worker that first reported it, can change it. A name you gave an account before stays visible to you alone until you, as that person, change it or press **Show this name to everyone**. The display order stays your own.
- For API clients: `usage_account_set` takes the shared name as `description`; `label` no longer changes the name of an individual account. The command line sends a new name as `label` too, so that an earlier Hub does not clear the private name there.
- This release updates the Hub image, the Worker archives for Linux, macOS and Windows, and the Linux packages.

## v0.35.41

- A managed Codex session whose editor still holds the `/quit` of Worker v0.35.34 or v0.35.35 is now updated when that command is followed by a line break, which is what Codex kept of the Enter sent in the same burst. v0.35.40 removed only a `/quit` without one, so such a session kept waiting with "the editor holds text or the screen is not at rest". As before, the Worker removes only a command its own record shows it typed into this very Codex process; a `/quit` a person typed is left alone.
- Such a Codex session that showed "Restart not confirmed yet; checking again" for good is restarted too: when the Worker's own `/quit` is still in the editor, its earlier restart demonstrably never reached Codex, so the Worker tries once more for that Codex process, after removing the command. Without that command on screen a restart that was not confirmed twice is still only watched.
- A managed Claude Code session typed into a terminal's own shell is restarted for the conversation, model and effort it has now, even when its command line named others: a launcher's default model, `--continue`, or an earlier conversation the session has since cleared. Until now such a session waited with "its start command cannot be extended safely to keep the conversation, model and effort". Settings given inline as JSON (for example `--settings '{"ultracode":true}'`) are typed again too.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.40

- A managed Claude Code session that was started by typing `claude` into a terminal's own bash or zsh (a tmux session opened without a command, as `tmux new -s name` does) is now updated too. Claude Code leaves with its own exit command, and once the shell is back at its prompt it runs the same command again, as it was started and with its options, plus the conversation, model and effort the session had. Until now such a session waited with "its terminal was not started by a command that runs it once and then leaves a login shell". A session started with options Minion does not type again, with another conversation or with `--continue` is left as it is, and Monitor Details say why; nothing is typed into a shell that is not at its prompt.
- A managed Codex session whose editor still holds the `/quit` that Worker v0.35.34 or v0.35.35 typed (its Enter never reached Codex) is updated again. The Worker removes that command by itself when its own record shows that it typed it into this very Codex process and Codex never left; a `/quit` a person typed is left alone.
- A session that holds a grant to every session of a Minion Android Worker, at level Control with Install apps, can install an app there when the Worker has no terminal session at all, including app v0.35.12. Until now the Worker was not listed for such a session, and the install was refused, until it had a shared session.
- The same holds for Minion files: with Receive files or Send files on such a grant, a session can list, pull or push files in the Android Worker's Minion files folder without a target session (`minion files ... --target <worker id>`). This needs the Android app of this release; an older app answers that it must be updated. Owners and API keys can now also pull from that folder without a session.
- The Access page tells a Worker that has no session yet apart from one that shares none: a freshly joined Worker that shares every session now reads "has no session yet", with the instruction to start one with New session, instead of "shares no session".
- A Worker that reports the Android app's own tmux server is treated as a hidden host also when its report leaves out the hidden flag, so the Hub setting and a refusal on the Worker page apply to it. The Unattended panel repeats why new sessions are refused when they are.
- This release updates the Hub image, the Worker archives for Linux, macOS and Windows, the Linux packages and the Android app.

## v0.35.39

- A person can start a session on a Minion Android Worker without first allowing hidden sessions in their account settings. Until now a new account was refused there ("New sessions on ... would be hidden"), so a freshly joined phone or tablet had no session, and sessions of other Workers had nothing to reach on it. Every session of the Android app lives in the app's own tmux server, so the account switch had no visible alternative on Android. The Hub setting `hidden_sessions` (allowed, disabled) and an explicit choice on the Worker page still decide first. A Hub fix; the Android app needs no update.

## v0.35.38

- A managed Claude Code session whose terminal was started fresh (for example `wb-session --wait-ready claude && bash -lic 'claude'; exec bash -l`, the way new workbench sessions are created) is now updated too. Claude Code leaves with its own exit command, and the login shell that the start script opens runs the script's own `claude` command with the conversation, model and effort the session had. Until now such a session waited with "Claude Code has not offered its own restart yet". This path needs a console that allows input, like the one for Codex.
- A session whose conversation cannot be resumed is left running. Claude Code keeps no record of a conversation that never received any input, so starting it again with that conversation would end at a shell. Before Claude Code is made to leave, on every path, the Worker now checks that the conversation's record exists; otherwise Monitor Details say that the session has no conversation to resume yet and updates once it has been used.
- A terminal that was started neither by a command that resumes the conversation nor by one that starts Claude Code once and then opens a login shell gets its own sentence in Monitor Details.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.37

- Monitor Details name the exact reason why a managed Claude Code session without a restart line is not updated by leaving and starting again, instead of the one sentence "Claude Code has not offered its own restart yet" for every case: its start command would start it in another permission mode than the one shown, the model and effort in its status row cannot be read, its start command names another model or effort, its start command cannot be extended safely, or the terminal host cannot make it leave and start it again. A start command that names only one of model and effort counts as one that cannot be extended. An older Hub with a newer Worker shows "Update installed; restarts when the session is idle" for these cases.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.36

- The exit command now reaches Codex. v0.35.34 and v0.35.35 typed `/quit` and Enter in one burst, which Codex reads as pasted text: the command stayed in the editor and Codex kept running. The command and Enter are now sent half a second apart, each only while the editor row is as expected. If Enter cannot be sent, the typed command is removed again.
- A Claude Code session that is updated by leaving and starting again keeps its model and effort. v0.35.35 ran the terminal's start command unchanged, so a session switched to another model came back on the launcher's default. The start command now names the model and effort shown in the session's status row; a status row that cannot be read, or a start command that names another model, leaves the session as it is.
- A restart that is not confirmed in time no longer ends with a paused monitor. In v0.35.35 the Hub retired such a monitor ("Monitoring stopped", automatic updates off) as soon as the session reported its new process, and the owner had to resume it. For two hours after an unconfirmed restart the Hub now keeps the monitor and only the Worker's verified answer moves it to the new process. A monitor paused this way within the last day is taken up again by itself, once.
- After a start command that first waits for the workspace to be ready, the Worker waits longer for the new session (up to about 45 seconds instead of 25) before it reports the restart as not confirmed yet.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.35

- A managed Codex session whose screen has no rule under the editor (a new conversation in Codex 0.178: the editor is followed by the status row and the hint) is now recognised as having an empty editor by one of Codex's own placeholder texts, so its update restart no longer waits with "the editor holds text or the screen is not at rest".
- A managed Claude Code session that shows no "restart to apply" line (a session nobody uses never shows it) is now updated when its terminal's start command resumes the conversation, as workbench sessions do: Claude Code leaves with its own exit command and the start command runs again on the installed version. Until now such a session waited for the line indefinitely.
- A Claude Code session that Claude Code restarted itself stays supported and its restart is confirmed. Claude Code adds `--model`, `--effort` and `--permission-mode` to its own command line at a restart; the Worker refused that command line, reported the restart as not confirmed and would have shown **Custom launch settings** at the next update. The modes default, manual, accept edits and auto are accepted; bypass, don't ask and plan are not.
- A restart that could not be confirmed no longer pauses the monitor for good. The Hub checks such a monitor again every 15 minutes, and the Worker then confirms the restart from the running program, or, when the old version still runs, tries again under all its checks. Nothing is typed by the confirmation itself. Monitor Details say "Restart not confirmed yet; checking again".
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.34

- A managed session that was left alone now gets its update too. Until now a Codex or Claude Code session was restarted only after a turn in the last hour, so a session nobody used kept its old version for as long as it stayed open. When a session has recorded no activity for an hour, the Worker now takes the conversation from the running program itself (the conversation file Codex holds open, Claude Code's own session record) and restarts it under the same conditions as before: nobody typed in it for 10 minutes, the console allows input, the editor is empty and the screen is at rest. The restart is confirmed the same way when the new program reports no activity.
- Claude Code activity reaches the Worker again. Since v0.35.16 a Worker enrolled before that version silently dropped every Claude Code status line sample and hook event, because its exporter file still held the older registration token. Claude Code usage readings stopped, and managed Claude Code sessions were neither restarted nor cleared ("Waiting for recent activity"). The Worker now renews that file by itself at its next start; running sessions need no restart. A remaining conflict is written to the Worker log.
- A managed Claude Code session in which `/clear` was used is restarted into its current conversation instead of being left on the old version. When Claude Code leaves instead of restarting in place, the terminal's start command is run again with the current conversation in place of the old one.
- Monitor Details say what an installed update is waiting for instead of the general "restarts when the session is idle": someone typed in the last 10 minutes, the console is not shared, the program is working or was active a moment ago, the editor holds text, the conversation cannot be established, or Claude Code has not offered its restart yet.
- A session is not restarted this way while its program has run for less than an hour, or while an earlier turn left work open (a scheduled wake-up, a question, an unfinished turn) in the activity the Worker still keeps, which covers the last 24 hours.
- This release updates the Hub image, the Linux, macOS and Windows Worker archives and the Linux packages.

## v0.35.33

- When a managed Codex session cannot be restarted after an update, monitor Details now say why instead of "Started by a command Minion cannot repeat". For example: "Not restarted: Codex was started with an option Minion cannot type again (-c). It updates at its next start." The reasons cover Codex being the terminal's own program, a program between the terminal and Codex, a prompt or an option that cannot be typed again (named by its option, never its value), options on both sides of `resume`, the launcher path, another directory or profile, an unknown conversation, the terminal's start command (unreadable, different from the running process, more than one Codex, not a plain command, no login shell at the end, another conversation) and a terminal host without the needed support. An older Worker or an older Hub keeps the old sentence. The new API field `update_reason` of a monitor holds the code.
- A Codex started from an interactive shell with a `-c` value in double quotes (for example a shell function that always adds `-c sandbox_mode="danger-full-access"`) is now restarted. Every typed word that contains `=` or double quotes is typed inside single quotes, so sh, bash and zsh pass Codex the identical argument. A value with a single quote, backslash, `$`, backtick, `!` or control character, or an empty or quote-only value, still is not typed, and this is checked before Codex is asked to quit.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.32

- A managed Codex session whose terminal was started fresh by a start script (for example `wb-session --wait-ready codex && bash -lic 'codex'; exec bash -l`, the way new workbench sessions are created) is now restarted after an update instead of showing "Started by a command Minion cannot repeat". After Codex leaves with its quit command, the login shell that the script opens runs the script's own `codex` command with `resume <conversation>`, so the user's shell setup applies as before. Nothing is typed if the conversation is not known exactly, the command has a prompt or more than one command, Codex does not leave, or the shell is busy.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.31

- Claude Code is kept current on workbench Workers: the scheduled update no longer skips a native installation that Claude Code itself marks as updating (`autoUpdatesProtectedForNative`).
- Managed Claude Code sessions started by the workbench are restarted after an update instead of showing **Custom launch settings**. The Worker accepts the packaged settings file that also sets `skipDangerousModePermissionPrompt`, the current Claude Code editor (prompt with a visible caret, the session name in the upper rule) and its restart offer shown above the editor.
- Workbench Codex and Claude Code sessions whose terminal start command looks the program up with `command -v` and clears a variable with `env -u` are restarted by running the start command again. They no longer show "Started by a command Minion cannot repeat". A Codex editor with earlier messages on screen qualifies too.
- A Codex daemon record left from an earlier boot no longer stops the scheduled Codex update.
- Monitor Details describe the restart of a session started by its terminal's start command and the 10-minute rule for attached terminals.
- A session is restarted once its conversation has recent activity: after the next turn, when it has been idle for 2 minutes and nobody has typed in it for 10 minutes. A session with no activity since it was restored keeps its version until then.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.30

- A Linux Worker now [keeps Claude Code and Codex current](docs/guides/usage.md) by itself: about every six hours it runs the vendor's own updater (`claude update`, `codex update`) for the installations it can verify. Running sessions are not touched by the install. It is on by default; the Harnesses page shows the last outcome and the next check per Worker and has the switch, and `harness_updates` is the local switch. A pinned Codex release is left alone.
- A managed Codex session is restarted on the new version when it is idle with an empty editor: Codex leaves with its own quit command and resumes the same conversation, either from the interactive shell that started it or by running the pane's own start command again when that command resumes this conversation. Any other launch keeps running and updates at its next start; the monitor says so.
- Guarded input to a monitored session (usage checks, **Keep context small**, restarts after an update) no longer requires a detached terminal. A session with a terminal client attached qualifies once nobody has typed in it for 10 minutes. Before, a session that always had a terminal open was never cleared or restarted.
- A managed Claude Code session that its terminal's own start command resumes (for example a workbench pane running `bash -c "...; claude --resume <conversation>; ..."`) is now restarted on the new version after an update, like a Codex session of the same kind. Before, these sessions were reported as **Custom launch settings**. Claude restarts itself with its own restart command. If it leaves instead, the terminal's start command runs again in the same pane, only when that command ends in a shell and the shell is idle again. The start command must run Claude exactly once. A session whose conversation changed since it started (for example after **Keep context small** cleared it) updates at its next start. Any other launch keeps today's answer.
- A Claude Code release that the scheduled `claude update` already installed is used for this restart directly. The Worker no longer waits to install the channel's newest release itself first.
- This release updates the Hub image, the Linux Worker archives and the Linux packages.

## v0.35.29

- [At reset](docs/guides/usage.md#estimate-at-reset) no longer stays blank when an allowance has a current balance and no reading six hours back. The Hub then uses the reading nearest to six hours, shorter or longer, and otherwise the average since the allowance started. Details and the API field `basis` name what was used. 
- The Pace column shows **too slow** in solid green, apart from the light green of **on target**.
- Subscriptions, Accounts and Sessions in Usage always show a checkbox on each row. Ticking rows shows the [token bucket](docs/guides/usage.md) move bar at once, with no Move to bucket button first. A row click still opens Details and keeps the ticks.
- **Keep harness updated** no longer reports **Custom launch settings** for a standalone Codex whose profile holds ordinary state that Codex writes itself: context-window and service-tier settings, per-tool approval choices of an MCP server, model announcement counters and the trust record of `hooks.json`. Hooks or providers defined in the configuration are still refused.
- [Keep context small](docs/guides/usage.md) is a new setting of a managed subscription monitor, on by default. A Linux Worker sends `/clear` to the managed Claude Code session at most every 12 hours, only when it is idle with an empty editor. Unshared or watched-only sessions are never typed into.
- An [RDP desktop](docs/guides/rdp.md) can be saved as a desktop Worker, also while it is unreachable. It is listed beside the Workers, keeps its connection after the browser sign-in ends, and can be granted to a Worker with View or Control; clipboard access is a separate choice. The Hub stores no password: sign in again after a Hub restart.
- The Linux tray sign-in window has an **Open in browser** button, and the tray says when `zenity` is missing.
- The Windows Worker preview is rebuilt from the current source. An explicitly attributed subscription reading keeps its account on Windows, where the Worker cannot read process evidence.
- This release updates the Hub image, the Linux Worker archives and packages, the Windows Worker preview and the Linux and Windows trays.

## v0.35.28

- [At reset](docs/guides/usage.md#estimate-at-reset) projects where each allowance will finish at the last six hours' rate. Subscriptions, Accounts, the Hub API and configured OpenTelemetry metrics share the same calculation. Shorter histories and conditional estimates are marked.
- Click or tap a Usage row to open its details. The original button, links, editing, text selection and bulk actions remain available. This release updates only the Hub image.

## v0.35.27

- On wide screens, Subscriptions and Accounts keep an older reading's age and budget gap together on one line. This release updates only the Hub image.

## v0.35.26

- [Managed Linux sessions](docs/guides/usage.md#multiple-profiles-sharing-one-installation) can use separate verified logins and a common native installation. Updates preserve running siblings. Previously blocked checks can recover when a capable Worker reconnects.
- [OpenTelemetry usage metrics](docs/guides/observability.md#subscription-usage-metrics) are enabled by default on a configured Hub metrics endpoint. Explicit metrics off remains effective. Administrators can match opaque account and allowance labels in Details.
- This release updates the Hub image, Linux Worker archives and Linux packages.

## v0.35.25

- In Subscription monitors, choose **Manage**, then optionally **Keep harness updated**. Routine status and private Haiku controls are in Details. Issues stay visible on the row.
- Renamed accounts show just the chosen name in the Account column. Saving a name or number restores the saved order in both Usage lists. The editor and Details retain the login.
- Pace uses an inline estimate marker and a compact budget gap. Open Details for your actual numbers, the formulas and how to interpret them.
- [Plan names](docs/guides/usage.md#plan-names) distinguish known subscription tiers. The Hub API returns the original plan alongside optional display fields. This release updates only the Hub image.

## v0.35.24

- [Usage](docs/guides/usage.md#read-your-budget-at-a-glance) keeps a recent conditional estimate in both the API and dashboard while the same reader waits for the next eligible check or runs it. Refresh cannot extend the estimate's lifetime.
- Accounts distinguishes the last observation, last native reply and new query attempt. The release changes only the Hub image.

## v0.35.23

- [Usage](docs/guides/usage.md#read-your-budget-at-a-glance) now distinguishes an older Claude balance returned again from a limit omitted by the latest check. **If unchanged** shows a conditional pace and forecast while preserving the original measurement time.
- The [Hub API](docs/guides/usage.md#read-the-same-figures-through-the-hub-api) keeps native check times and previous-hour comparisons separate from measured use. Identical replies never imply zero spend.
- Automatic checks favor the last successful Worker for 15 seconds after the next due time. This keeps more comparisons available when several Workers see one subscription. A Codex inventory refresh also preserves independent Claude checks on the same host.
- Only the Hub image changes. The Linux Worker remains at v0.35.22.

## v0.35.22

- [Subscription monitors](docs/guides/usage.md#monitor-a-subscription-from-a-session) distinguish active and paused selections, let an owner resume verified sessions together, and show why an update is blocked. A verified restart can wait for the matching inventory without losing both preferences.
- Codex uses a native model-free check. The Linux Worker verifies the profile and model before any optional isolated Claude Haiku fallback, including after a harness change. It keeps interactive model selection and chat history intact.
- [Harness updates](docs/guides/usage.md#automatically-update-a-monitored-harness) support verified user-local Claude data directories and report distinct installation and launch constraints.
- This release updates the Hub image, Linux archives and Linux packages. Other components retain their prior signed builds.

## v0.35.21

- [Usage](docs/guides/usage.md#read-your-budget-at-a-glance) compares each subscription with its own reset, marks the current point in the week and shows remaining time, recent spending and forecasts. The authenticated Hub API returns the same measures and running-session token coverage.
- The two account lists show private display names, numeric ordering and compact Worker IDs. Refresh updates open averages and reads delayed quota results in place. Older measurements show their age and eligible groups retain a dated last-known average.
- This release updates only the Hub image. Workers and all other payloads retain their previous signed builds.

## v0.35.20

- [Usage](docs/guides/usage.md) retries a temporary Claude quota failure on the normal five-minute schedule and shows the next eligible check. Account-wide and model-specific limits have separate rows with Warsaw times. The Hub fingerprint fits beside the navigation controls.
- [Subscription monitors](docs/guides/usage.md#monitor-a-subscription-from-a-session) survive a brief gap in a Worker scan. Resume the same verified account or explicitly choose a first account for an earlier unverified selection. The per-session update and restart setting stays separate from a private refresh prompt.
- This release updates the Hub image. Use Linux Worker v0.35.19 for private monitoring and maintenance. All other components retain their existing builds.

## v0.35.19

- The Linux Worker rechecks a refreshed Claude Code login on the next eligible quota request. A native Codex process under its npm launcher or an ordinary sandbox setting can retain the correct [subscription monitor](docs/guides/usage.md#monitor-a-subscription-from-a-session).
- A separately authorized [harness update](docs/guides/usage.md#automatically-update-a-monitored-harness) can run on a private session without sharing the terminal. The Worker can verify a native Claude restart under a waiting shell and update eligible signed Codex standalone packages. Ordinary interactive Codex conversations stay open.
- This release builds Linux Worker archives and packages. The Hub image remains at v0.35.18. A compatible Hub is required to select the optional fixed Claude refresh on a private console.

## v0.35.18

- [Subscription monitors](docs/guides/usage.md#monitor-a-subscription-from-a-session) retry after temporary detection gaps and keep the original selection. A confirmed replacement still pauses monitoring. When the current account and session match, the owner can choose **Resume monitoring** in one action. Automatic updates stay off.
- The Hub distinguishes private read-only monitoring from permission to send a refresh prompt. A verified Ultra account can recover an older identity rejection at the next eligible check without waiting through an extended failure delay.
- This release updates the Hub image. It carries the Linux Worker from v0.35.17 and retains the signed builds of all other platforms.

## v0.35.17

- Linux Workers now recognize [Claude Ultra](docs/guides/usage.md#claude-code-limits) when a verified Max 20x account reports different plan names during startup and usage checks. Each profile keeps its own identity and genuine weekly limits.
- A temporary profile lookup failure now reports unavailable. The detached reader can recheck routine startup bookkeeping without trusting a changed credential file.
- This release updates Linux archives, Debian packages and RPM packages. The Hub image and other components keep their previous signed builds.

## v0.35.16

- [Usage](docs/guides/usage.md) now uses compact, full-width tables. Open **Subscription monitors** to start and stop monitoring. **Move to bucket** shows its own choices and row count.
- Linux Workers identify each active Claude Code and Codex profile independently. The Hub distinguishes verified harness accounts from aliases and Worker ownership.
- Compatible Claude Code profiles can report subscription limits through a native, turn-free query. Empty status-line redraws preserve verified readings. A login alone never makes a quota fresh.
- [Optional harness maintenance](docs/guides/usage.md#automatically-update-a-monitored-harness) updates supported user installations and verifies eligible idle Claude Code or dedicated Codex monitor restarts. An ordinary Codex conversation stays running if its package is updated.
- This release updates the Hub image, Linux archives and Linux packages. Other platforms keep their previous signed builds.

## v0.35.15

- Open [RDP desktops](docs/guides/rdp.md) from the Hub. Connect with a username and password, review an untrusted certificate once, and review a replacement before reconnecting.
- Watch a live desktop, expand the viewer, or drag around one visible region. An unchanged view returns no new image. A selected region stays fixed if an application moves.
- Share view, keyboard and pointer control, and optional Unicode clipboard access with specific enrolled Workers. The local CLI and MCP can request bounded observations and copy text between two eligible desktops through the Hub.
- This release updates the Hub image, native Workers and Linux packages. Android and tray applications retain their previous builds.

## v0.35.14

- A Worker owner can mark a Claude Code or Codex session for [subscription monitoring](docs/guides/usage.md#monitor-a-subscription-from-a-session) in **Usage → Sessions**. Private sign-in alerts and periodic checks leave ordinary session access intact.
- A compatible Linux Worker can refresh a stale Claude subscription with one fixed, potentially billable turn in a verified idle, shared session. A new measurement is required before automatic repeat. Codex keeps its native quota reader. API keys and private consoles receive no automatic text.
- The Hub keeps account freshness separate from display-source preferences. The Linux Worker preserves the original quota time when a status line redisplays old windows.

## v0.35.13

- Linux Workers find active Claude Code and Codex profiles in isolated tmux sessions, associate subscription limits with the matching account and install permitted usage integrations without requiring console sharing.

## android-v0.35.14

- An eligible update-only app upgrade submitted silently from the Hub stops if Android asks for confirmation. Minion reports whether Android refused the request or needed approval. The diagnostics journal records the conditions of that attempt without listing applications or recording file paths.

## android-v0.35.13

- Android can check the version and signature of a requested phone or TV launcher app before updating it. A package that Android hides is reported as unknown, even when Minion previously installed it. Update-only requests still require a verified installed package.

- If Android denies a silent Worker upgrade while locked, an eligible device can retry once after a normal unlock. Minion releases the hold on new sessions while waiting. The retry needs a fresh idle check and never opens a confirmation dialog. A cancellation or a prompt that Android already showed prevents this retry.

## v0.35.12

- An approved Worker stays connected to Hubs with the supported usage policy, including v0.34.1. A separate local review step is no longer needed. Update the existing Worker in place to recover a pending registration.
- Baseline usage reporting starts on approval for shared and unshared sessions. The Worker reports available metadata and subscription limits. Existing access grants still control terminal contents and actions. The local usage command distinguishes default reporting from explicit acceptance. New native profile edits still require explicit permission.
- The Android Worker includes the personal-device setup changes from android-v0.35.11. The controller and Hub image are unchanged.

## android-v0.35.11

- Personal Android devices can use Minion without the managed setup checklist or a pairing prompt. The managed option stays in Device settings. A Hub request can offer a quiet notification. Leaving setup clears the reminder.
- For a new app Minion requests Android's normal confirmation. It requests a silent update when the installed package, installer or update owner, target SDK and permissions allow it.

## v0.35.10

- The Hub can recover an automatic Android Worker update after a terminal Android permission refusal. It sends the verified APK to the enrolled controller with a separate authorization for that upgrade. The Worker waits for idle. The Hub requires the signed result and a new connection on the requested build before recording success. A cancellation or a confirmation already shown stops automatic recovery.
- Update the Hub, the Android Worker and the controller together for managed recovery. See [setting up an existing device](docs/guides/android-dedicated-devices.md#make-an-existing-device-hands-off). Older components continue to support the ordinary Android update path.
- The APK-only workflow runs race tests in parallel when matching CI evidence is unavailable. Android release builds run the corresponding unit tests before signing.

## android-v0.35.9

- The Android Worker now checks the candidate APK's target and Android permissions before requesting a silent self-update. If Android refuses with "Permission denied" before showing a prompt, Minion retries once with Android's confirmation. It remembers the retry across restarts and respects cancellations. The new behavior applies to upgrades started by this version.
- Android-only release jobs build the selected APK and check the exact source tree before reusing completed race tests. Host and Android vet still run on the tag.

## v0.35.8

**Android self-update held back while the device is locked.** The Android app and the Hub image are rebuilt; the Worker archives, packages, trays and the controller are carried from v0.35.7. Update the Hub, then the Android app.

- Some Android builds (seen on HyperOS 3 / Android 16) abort an update installed while the screen is off or Minion is in the background with "INSTALL_FAILED_ABORTED: Permission denied" and no confirmation. The app now reports this as `os_blocked_background` instead of `aborted_unknown`, keeps the update pending, posts a "Confirm the Minion update" notification and runs the update again once by itself when the device is unlocked, and whenever the Minion app is opened (the notification opens it, so Android's confirmation can appear in front). The Hub's update status says so in plain words.
- The app's diagnostics journal records every update step: the install session, the commit and each result Android sends (status, message, the names of its extras and whether the screen was on, the device locked or idle and Minion in front).

## v0.35.7

**Security and setup follow-ups (the Astra list).** The Worker archives and packages, the trays and the Hub image are rebuilt; the Android app and the controller are carried from v0.35.6, whose Android app and Hub image already contain these changes (they were merged before v0.35.6 was cut). Update the Hub first, then the Workers and the trays. A new `minion worker up --new-key --register` needs an updated Hub (an older Hub cannot confirm that it accepts registrations, so the command keeps the working key and says so).

- `minion worker up --new-key --register` keeps the working key when self-registration is off on the Hub, or when the Hub is too old to confirm that it accepts registrations; nothing is retired or registered then.
- `minion worker up --replace` holds the enrollment lock across the move of the profile and through a rollback, so an enrollment started in another shell can no longer write into the wrong identity or be deleted.
- Windows: a killed `minion worker reset` or enrollment no longer leaves a lock file that blocks the next run.
- `minion worker reset` and `--replace` now tell the old Hub to remove a Worker whose invitation-key enrollment or legacy pairing lost its welcome; a failed `--new-key` renewal keeps that record.
- A Worker that leaves (reset, replace, new key) while its Hub runs on a database restored from before its enrollment is recorded as removed there, so a later restore of a newer backup cannot bring the key back.
- Automatic removal of offline Workers: after a Hub stop without a clean shutdown (killed, crashed, power loss), every Worker's offline time starts again, so a Worker that was connected when the Hub went down is never removed too early.
- `minion login` on a Hub with an identity provider shows the Hub sign-in page and its code right away beside the device sign-in, and the provider menu of a Hub with several providers offers "Hub account", so a person with a local Hub account no longer waits for the device sign-in to time out.
- Each installation of the Claude app plugin is a Worker of its own, with its own key and name. After the upgrade the installation that starts first keeps `~/.minion-claude-app` and its enrollment; another one gets `~/.minion-claude-app-<id>` (or `-unidentified` for a launcher that does not name its installation).
- `minion worker access log --state-dir <folder>` shows the access log of a Claude app installation's Worker, as `minion worker status` does.
- A Worker acknowledges a changed access map only after it has recorded it in its local access log; if it cannot, the new map stays in force, the Worker reconnects and the Hub sends it again. `minion worker status` shows who can access the Worker even when its access log cannot be read.
- The Hub passes a signed Worker call's arguments byte for byte, to the target and back in a file transfer's admission, so callers whose JSON is formatted differently from Minion's own are no longer refused with `caller_proof_invalid`.
- A retry of a signed write with the same `request_id` goes to the destination of its first attempt, also when attempts overlap or the name moved meanwhile; a `request_id` reused for another write is refused with `conflict`.
- A Worker set up from the tray (Connect to a Hub) records its usage consent as the Hub's install commands do, so it comes online once approved; the code dialog says so in one line.
- The Hub's Docker Compose command accepts Worker names such as `build+arm`, never reuses the identity volumes of another installation with the same name (it takes the next free project name and says so), and ignores an inherited `COMPOSE_PROJECT_NAME`.
- Docs: a session-scoped API key follows the session name; revoke it before the name is used again.

## v0.35.6

**Make an existing Android device hands-off from the app, with nothing erased and no PC.** The Android app, the Minion controller and the Hub image are rebuilt; the Worker archives, packages and trays are carried from v0.35.5. Update the Hub, then the Android app (the app installs the new controller itself in the hands-off steps).

- **Make this device hands-off (existing devices).** The Worker page has **Make hands-off** (the Worker's owner or an administrator, like Install); the device opens the guided screen, or a notification that opens it, and the Hub says which. In the app it is under **Set up this device**, and it is offered where an install waits for a tap. One button per step: a one-time code from the Hub (bound to this Worker), install or update the Minion controller (checked digest, package and release signer; Android confirms once), pair device control (Settings beside Minion; a pairing made before is reused), Android's preconditions read first (other device owner, other users or a work profile, signed-in accounts including the Mi account, with a button to Settings > Accounts), then the controller runs `dpm set-device-owner` over its own loopback adb and enrolls. The controller trusts the Hub only after the Hub's signed confirmation of its key. Afterwards `minion apps install --unattended` and `minion device packages` work with nobody at the device; sign back in to your accounts. Works with session sharing on (the controller uses its pairing only for its own setup commands then). The QR code stays for new devices during their first setup.
- **Set up this device.** One list in the app: Install unknown apps, Battery unrestricted, Notifications, HyperOS Autostart and battery saver "No restrictions" (where those screens exist), Lock Minion in Recents, Make this device hands-off; each with its state and one button to the exact Android screen, and Done / Not on this device marks for what Android cannot report. It opens once after the first join and after a step regressed, never blocks the app, and the Worker page shows the same list read-only.
- **Silent Minion updates: who may update Minion.** The Worker page shows the installer of record and the update owner, and whether the next Minion update asks once on the device (after it Minion is its own installer and Android normally updates it silently).
- **Update to a release that carries the installed Android build: up to date.** `worker_update` answers `up_to_date` (success, nothing to do) instead of failed "already installed", also when it is found after the download; automatic updates, Update and Update all treat it as done.
- **Older CLI without `--allow-new`.** Its install request still means "update only"; a refusal now says how to install a new app (`--allow-new`, a current CLI, or Install on the Hub).
- **`worker_unattended` / `worker_unattended_panel`.** Read the applied Unattended state of a Worker through the API (state on the device, who set it, effective update mode, hidden sessions).
- **Docs.** [Dedicated Android devices](docs/guides/android-dedicated-devices.md) describes making an existing device hands-off; the docs and the Hub no longer describe a reset as the way.

## v0.35.5

**The Minion controller APK; the Hub image is rebuilt, everything else is carried.** This release publishes the signed controller (`minion-android-controller-0.35.5.apk`), the separate Android package that a dedicated device installs from the Hub's provisioning QR code (Add worker, Dedicated Android device). The Hub image is rebuilt without code changes so that it offers the controller of this release: a Hub offers the Android packages of the release its image belongs to. The Worker archives and packages, their SBOMs, the trays and the Worker APK are copied byte for byte from v0.35.4 after checking its signatures. Update the Hub (Docker image) to make dedicated devices; Workers and the Android app have nothing to update.

## v0.35.4

**Android remote management, part 2.** A dedicated Android device enrolled with the Hub's provisioning QR code installs, updates and manages apps with nobody at the device: a separate Minion controller (its own app user, device owner) installs only what the Hub signed for that job and signs its result back. The Hub finds newer Android builds by itself, retries automatic updates, and updates every outdated Worker eight at a time. Update the Hub first, then the Workers and the Android app. The controller APK is not published in this release yet (its release-pipeline integration follows).

- **Dedicated Android devices: install apps with nobody at the device.** An administrator makes a provisioning QR code on **Add worker** (**Dedicated Android device**, one button); a new or reset Android 12+ device scans it in its setup wizard. The new **Minion controller** (a small separate signed package, `minion-android-controller-X.Y.Z.apk`, with its own app identity, no shell or terminals) becomes device owner, installs the signed Minion app from the release, joins it to the Hub approved and binds its own key once. From then on every app install from the Hub is committed by the controller silently, only after the Hub has re-checked who asked and signed an authorization for exactly those bytes; the audit records whether the controller's own signed result was verified. `minion apps install --unattended` refuses before anything appears on a device without an eligible controller. An ordinary device installs as before.
- **Managed package operations.** `minion device packages list|hide|unhide|disable|enable --target WORKER` and `minion device power` (op `device_packages`) act through the device's controller for the owner or an administrator, with shared sessions and no debugging; each operation is signed by the Hub, the result names the backend and the effective state, and a session on the device cannot invoke the controller. Disable and enable report "unsupported" for now (Android gives a device owner no general disable or enable; hide and unhide work).
- **Worker page: Managed packages.** An Android Worker with a controller has a Managed packages panel: Power status, Show packages, and Hide or Unhide on a listed package, one button per operation and no confirmation.
- **Managed installs are bound to the chosen file and the controller's proof.** The file list carries each APK's SHA-256; an install from the Worker page (or `minion apps install --sha256`) installs only those bytes, so a file replaced at the path is blocked as `file_changed`. A managed install is reported installed (and `--wait` exits 0) only once the controller's signed result is verified; package results are believed only from the controller's signed canonical result. A dedicated device gets the Unattended preset at enrollment, keeping explicit choices, and its page shows installs as ready through the controller.
- **`--unattended` cannot be downgraded by an older Hub.** The request names its APK in `unattended_path`, so a v0.35.2 Hub or forwarding daemon refuses it instead of forwarding an interactive install.
- **Android: the controller's state is shown.** The app and the Worker page's device panel show whether a controller is absent, not device owner, setting up, not confirmed by the Hub, revoked or ready, with the reason and next step.
- **Android device control (optional adb pairing) moved into the Minion controller.** The pairing screen, the adb key, the SPAKE2 library and the provenance provider live in the controller's own app identity (signed release: arm64-v8a and armeabi-v7a), so terminals of the device cannot read the key; the Minion app relays the dedicated Worker's bridge connections to it. Enable needs no second dialog; Pair is one action with the code typed in the app (Settings opens beside Minion on a tablet; the overlay keypad remains a TV convenience). A connection that breaks during the handshake keeps the pairing and retries with a fresh discovery; only Android's refusal of the key ends it. A paired TLS connection is preferred over a pending TV dialog, a failed port is set aside for a while, and a bridge that could not start is reported as such.
- **Android guides updated.** Installing Android apps, Android app updates, Android device control, the Android README and the device control contract describe the current behaviour (one Install, install jobs, Unattended, Pause work, diagnostics, effective update policy, the Minion controller); new guides: [Dedicated Android devices](docs/guides/android-dedicated-devices.md) and [Android on HyperOS](docs/guides/android-hyperos.md) (setup and recovery). `minion files` and `apps status` help name the Android Minion files target and the jobs.
- **Hub: Android updates without a Hub update.** The Hub lists the published releases itself (at start, when the channel changes, and hourly while an Android Worker is set to Automatic, with cached conditional requests) and verifies the signed metadata of each APK, so it offers and sends a newer Android build (also an APK-only `android-vX.Y.Z` release) than the one its own image ships. Every path uses the same answer: automatic updates, Update, Update all outdated, the pages and Add worker. A carried APK is sent as its original release; with release discovery off an explicit Update still sends the Hub's own Android build.
- **Hub: automatic Android updates are retried and remembered.** Each attempt is stored per Worker and build, so a Hub restart neither repeats nor forgets it. Only a failure of a known passing kind is retried by itself, after 1 h, 6 h and 24 h (an offline device just waits); a prompt, a refusal, a bad signature, a rollback or an unclear outcome is shown and waits for Update. Success is recorded when the device reconnects with the new build.
- **Hub: Update all outdated updates every outdated Worker.** Eight update at a time; the Hub starts the others as these finish, instead of asking for another click.
- **Hub: the App updates panel of an Android Worker** shows the last release check, the channel, the next check, the newest build for this device or exactly why there is none, and the automatic attempt with its next retry.

## v0.35.3

**Android remote management, part 1 (every artifact is rebuilt).** The Android Worker is managed from the Hub with nobody at the device: one Install installs (no checkbox, no Minion question), installs are durable jobs with ids that survive restarts and Minion updates, the tablet stays reachable with the screen off, read-only diagnostics work with debug off, and Pause work keeps the connection. The Hub, the Worker and CLI on every platform, the tray and the Android app share new protocol features, so update the Hub first, then the Workers and the Android app. Silent first installs on a fully managed device come in the next release.


- **Pushing the same APK twice no longer fails.** `minion files push` sends the file's SHA-256 (`sha256` of `file_push`); a current Worker checks the bytes against it, reuses an identical file already at the destination, and puts changed bytes under the first free name (`app-1.apk`, taken atomically so concurrent pushes never collide) unless `--overwrite` is given; the result names the actual destination and says when a file was reused. An older Hub or Worker keeps the previous behaviour.

- **The Unattended preset reaches the device live and is confirmed.** A change is sent on the Worker's existing connection (control frame `hub.policy`, Worker feature `hub.policy.v1`) without reconnecting, so running transfers and sessions continue; the Worker stores it for the app and acknowledges it, failed deliveries are retried and a reconnect reconciles. The Worker page shows whether the device applied it, has it pending, gets it when it connects, or runs an app too old to take it. The preset is assigned only to a Worker the Hub has seen connect as Android; removal is always allowed. A reset or another Hub forgets the stored policy on the device.

- **Your rights on a Worker are the Hub's real decisions.** `worker_rights_get` (and the Worker page's "Your rights here") decides each action for you on that Worker or session with the Hub's own authorization, including People and API keys off and a key limited to sessions, says why one is refused, and shows your key's expiry and the grants your session carries there with their expiry.

- **Registration shows the provider and the request deadline; an ended registration is replaced with one join.** The Hub sends the identity provider and when the request expires (`provider_name`, `request_expires_at` in `register.pending`, optional) for registrations and pre-registrations; the app and `minion worker status` show them apart from the sign-in code's own lifetime, and say that the Hub decides the owner at approval. A rejected, expired or stopped registration of an unpaired device is replaced by the next Scan, code or sign-in in one submission; a request that still waits and an established enrollment are kept.

- **Pause work keeps the Worker connected.** A new **Pause work** mode keeps the Hub link and heartbeats, takes no new work and still answers status, diagnostics, cancellations and **Resume work**, which the owner or an administrator can press on the Worker's page in the Hub (`worker_pause_state`, `worker_resume_work`; CLI `minion worker pause-work` / `resume-work`). The local hard disconnect (`minion worker pause`) stays as before; a pause marker that cannot be read is now shown with its recovery.
- **Android: stable connection controls.** Pause work, Resume work, Disconnect, Resume connection and Stop moved to their own Connection section at the end of the screen, away from Install and Update and from the first D-pad focus; each is a separate command that waits for the Worker's answer. An Unattended device shows no Pause, and its notification offers Open controls instead of Stop.
- **Android: screen-off reachability.** The Worker service keeps one partial wake lock (Unattended devices on battery or charger, other devices while charging), renewed while needed and released on Stop, pause or failure; the screen shows battery exemption, charging, idle, background restriction, the last network change and Hub heartbeat, offers one battery settings action while Minion is not exempt, and a short HyperOS guide. Screen on, unlock, charger changes and a stale link trigger a reconnect check.
- **Android: startup recovery and exit evidence.** A start Android refused is retried with a bounded backoff; a slow status read after a boot no longer leaves a set-up Worker stopped. The app journals service lifecycle, power, pause and recovery events, earlier app exits (Android 11+) and the exit value of the native Worker with a short redacted error summary, for the Worker's diagnostics.
- **Android: Hub address override.** The screen shows the override's last connection error and clears it with an immediate redial while the Worker runs, without touching the enrollment.
- App install: one Install on the Worker page or `minion apps install` installs a new app or updates an installed one; the "Allow a new app" checkbox is gone. Installing the same version again reports "already installed". `--update-only` accepts only an update, `--reinstall` installs the installed version again, and `--allow-new` stays as the older name of the default.
- App install jobs: every install on an Android Worker is a job with an id that survives restarts and Minion updates. Several installs queue instead of being refused or replacing each other; one waiting for a confirmation on the device no longer blocks the next. `minion apps status --id ID`, `minion apps cancel ID` and `minion apps install --wait` (exit 0 only when the app is installed) are new; the output always shows the job id, phase, cause and next action. The Worker page lists the jobs and follows a running one until it finishes, browses folders of Minion files and shows how large an APK can be installed with the free space. The Hub audit records an outcome that arrives later, by job id.
- App install jobs and authority: a job that waited in the queue, and a lost Android confirmation that is recreated after Minion restarts, go on only after the Hub confirms again that the person, key or grant that asked may still install apps on the device, for the same device enrollment and the same APK; otherwise the job ends with that reason. A recreated session keeps the original 30-minute deadline and happens at most once.
- App install outcomes reach the Hub audit by job id even when nobody watches: the Worker keeps each final outcome until the Hub has recorded it, sends it again after a reconnect, and the Hub records it once per outcome (a late success after an expiry is recorded as a correction), attributed to the person who asked.
- App install space check: an install needs room for three copies of the APK (four with its upload) besides the reserve of file transfers and what other queued installs still need.
- Android app install: an app that Android hides from Minion is no longer treated as "not installed"; a failed lookup is reported as such, and an update signed with a rotated key (APK signature lineage) is accepted.
- **Remote diagnostics without debug (Android).** The owner or an administrator reads the last hour of the Worker's connection events and the app's lifecycle, power, package, pause, recovery and exit records from the new Diagnostics panel of the Worker page (or `worker_logs`), with remote debug off. Records are redacted, bounded and rotated; every read is audited; switching debug logging still needs `allow_debug_remote`.
- **Why a Worker went offline.** The Worker page shows the last disconnect with the transport reason the Hub observed kept apart from the confirmed cause (a planned stop, restart, pause or update the Worker announced, or found in its journal after reconnecting) or "unknown", also while the Worker is offline. The `worker_offline` event carries the observed reason.
- **Device state on the Worker page.** An Android Worker reports its device status (service, pause, battery, notifications, install capabilities, package, Hub address override) live; the Hub keeps the last known one and shows each blocked capability with the layer that blocks it and the next action, plus the last verified connection, whether the Worker reconnects by itself and any pending automatic removal (`worker_diag_status`).
- **No disconnect loop while the usage registration is pending.** A Worker whose usage registration is not accepted yet stays connected in a restricted state (diagnosis and signed updates only) instead of closing the link; the usage choice made at join stays bound to its pending registration through a delayed approval.
- **Stale Hub address override.** After a network change or repeated unreachable dials the Android Worker tries normal name resolution of the Hub's hostname (same TLS name and pin, never after an identity mismatch); `minion worker status` shows the override and the last resolution error.
- **Unattended preset for an Android Worker.** An administrator makes an approved Android Worker unattended with one button on its Worker page (**Unattended**, `worker_unattended_set`); the Hub stores who did it and when, tells the Worker, and the app reads it. Assigning it allows hidden sessions on that Worker where it has no own choice (so a fresh owner can open a session at once); a refusal that stays in force (Hub setting, the Worker's own Refuse) is shown with the result.
- **Push an APK to an Android Worker without a session.** `minion files push --target WORKER ./app.apk` and `minion files ls --target WORKER` (the Worker id alone) use the Worker's Minion files folder, the folder `minion apps install` reads: it works on a new Worker, with sharing off and when a pane sits in a subfolder. It is decided on the Worker for its owner, an administrator or an API key that names the file actions, separately from session grants. `WORKER:SESSION` is unchanged. Needs a Worker that announces `files.worker_scope.v1`.
- **Android: file transfer shows Send and Receive.** The main screen shows whether files may leave and arrive and which setting restricts a direction, instead of one tick that turned a send-only or receive-only choice into on or off. **Change file transfer** keeps the four choices; an unreadable settings file is named as the cause.
- **Hub: your rights on a Worker, and one automation key.** The Worker page lists what you may do there (view and type in sessions, list and pull files, push files, install apps, each separately) and offers **Create an automation key for this Worker**: one action that makes an API key for that Worker only with view, file and app install actions, shown once.
- **What callers can do on a Worker.** The Worker page shows create, view, type, upload and install separately and names the side of a refusal: the Hub (preview only, hidden-sessions policy) or the device (its own preview_only or allow_new_sessions, which a Worker now reports when it connects). The Android app's share tick moved to a **Change sharing** control under a line that says what is shared.
- **Android: joining asks nothing else.** Scan QR code asks only for the camera, and a typed join or sign-in asks no permission question on submission; notifications are optional under **Allow notifications** on the main screen. A rejected, expired or stopped registration says how to join again and offers joining (also the typed code, without a camera) on the same screen.
- **Send to an Android shell without "Send anyway".** On an Android Worker the session page's Send goes straight to the shell it shows (`send_text` with `shell`, Worker feature `send_text.shell`): only the shell guard is lifted; an open dialog and a busy agent keep theirs. The result says Submitted, Typed or why it was not sent.
- **Which layer refused.** The help of every generated command lists who can refuse it (the Hub, the Worker's own settings, the MCP client); a read-only `minion mcp` tells the model that this client leaves out the write tools; a standing-rule refusal says it came from the client, not the Hub.
- **Android: no Minion Install step before Android's confirmation.** When Android asks to confirm an app install or a Minion update, its own confirmation opens once when the Minion screen is open and unlocked; otherwise one notification per job opens exactly that confirmation. The "Install <app>" button, the "Allow Minion to install updates" question and the Android 10/11 approval step are gone; a missing "Install unknown apps" permission no longer refuses installs (Android asks for it in its own flow), and **Allow Minion to install apps** is shown whenever it is missing, whatever the update setting. Notification setup moved out of scanning and joining into **Notifications: allow install confirmations**; a job whose notification cannot be shown stays pending in the app and on the Hub.
- **Android self-update outcomes.** An update attempt is reconciled after a restart (stored results, the session Android still holds, the installed version) before anything is cleaned up, on the device and in the Worker; installed, declined in Android's confirmation, cancelled, interrupted, blocked by Android (with the blocking package), aborted without a named cause and incompatible are reported apart with a remote Retry, never inferred from elapsed time, and a confirmation already shown is never shown again by itself. `worker_update_status` and `app_install_status` report the installer of record and update owner of the app.
- **Android install capabilities.** The device status reports new app, existing app and self-update separately (silent, Android asks, blocked or unknown, with the layer and next action), the self-update eligibility for Android 12 to API 37 (unknown for later releases), and the actual notification permission and channel state.
- **Android: Minion files browser.** **Minion files** lists the private Minion files folder in the app, with **Install** (the ordinary install queue, recorded as a local install) and **Export to Downloads** (a copy in Download/Minion, visible in the Files app) per APK; Minion's own APK is routed to the signed Update.
- An app install sent while the Minion app has not reported yet waits and starts when it does, instead of asking to open the app.
- **One effective update policy (Android).** The Worker page shows how the Hub updates an Android Worker, what decides it and whose choice it is, also to its owner (with who can change it): explicit Off wins, then an explicit Manual or the device's legacy Ask setting, then the Unattended preset (Automatic, with the administrator who assigned it), then Manual when nothing was assigned. Manual is now stored as a choice. Assigning a Hub policy or the preset moves a device's legacy Ask once to Hub Manual and the app to Automatic, delivered live and confirmed by the app; a deliberate Off is kept, the Worker's `remote_update` follows the app's setting at once. Update and Update now no longer ask a second time: the restart impact is shown beside them, in the app too; Update now advances an update that waits for an idle moment without downloading it again, and new sessions are held only around the commit itself. A legacy Ask waiting in the app is reported as such, never as an Android confirmation.

## v0.35.2

**Hub only; every other asset is carried.** Only the Hub image is built. The Worker archives and packages for Linux, macOS and Windows, their SBOMs, the tray and the Android APK are copied byte for byte from v0.35.1 after checking its signatures (Worker, packages and tray: the v0.35.0 builds; APK: the v0.35.1 build), and `release-manifest.json` names the build of every artifact. Update the Hub (Docker image); Workers, native Hubs and the Android app have nothing to update.

### Release process

- **One build script per artifact; a release builds only the artifacts it names.** The release commit says which artifacts to build in `release/ARTIFACTS` (`hub-image`, `worker-linux`, `worker-macos`, `worker-windows`, `worker-packages`, `android-apk`, `tray-linux`, `tray-windows`, `tray-macos`, or `all` on purpose); everything else is carried from the previous release. There is no default that builds everything. See CONTRIBUTING.md, "Releases".
- **Faster releases.** The tag reuses the CI results of the merged pull request instead of running the tests again, the install smoke tests run only for rebuilt artifacts, and the CI checks run in parallel shards.

### Changed

- **The Hub compares Workers with the build its release ships.** The Workers page, **Update**, **Update all outdated** and the Android app auto-update treat a Worker on a carried build as current and update to that build, never to the release name; a Hub carried into a later release takes these builds from that release's signed manifest, so phones are offered the newest APK.
- **A release that carries the running build is not an update.** The Hub's release check and its Docker and TrueNAS self-updates report "already up to date" when the newer release carries the running Hub image.
- **Add worker:** the ADB paragraph no longer asks to accept usage monitoring in the app.

## v0.35.1

**Android only; other assets are the v0.35.0 builds.** This is the first component release: only the Android APK is rebuilt. Every other asset (Worker archives and packages for Linux, macOS and Windows, their SBOMs and the tray) is the v0.35.0 build, verified against the signed v0.35.0 checksums and copied byte for byte under the v0.35.1 file names, and the Hub image is the v0.35.0 image, tagged and signed for v0.35.1. checksums.txt (which now also lists the deploy scripts) and release-manifest.json (with a new `components` object that names the build of each component: `hub`, `worker` and `tray` v0.35.0, `android` v0.35.1) are new and signed for v0.35.1. Workers and Hubs of v0.35.0 have nothing to update. Update the Android app to get both fixes.

### Release process

- **Component releases.** A release rebuilds only the components whose sources changed since the previous release (Hub image, Worker archives and packages, Android APK, tray) and carries every other asset forward from the previous release after checking its signature; see CONTRIBUTING.md, "Releases". The install smoke tests expect each carried component's recorded version.

### Changed

- **Android: scanning and joining need no tick.** **Scan QR code** opens the camera and the first valid invitation joins at once; the box "I accept usage monitoring for this enrollment" that had to be ticked before the camera read anything is gone, and so is the share box. Joining (scan, invitation code or sign-in) accepts usage monitoring and shares the device's sessions with the Hub by default; one line on the screen says so, **What is shared?** shows the full disclosure, and sharing can be changed later on the main screen. The safeguard stays on the Hub: a device that joins with a code waits there for approval (compare its six key words) unless the code was made to approve at once, and a sign-in registration is confirmed on the Hub. **What is shared?** now also explains session sharing, and scanning holds while it is open.

### Fixed

- **Android: installing an app from the Minion files folder.** On devices where the app's data path goes through a symbolic link (`/data/user/0` -> `/data/data`), `minion apps install` was refused every time with `files_root_unknown` ("the path of the folder of the session contains a symbolic link") and `minion apps status` listed no files, although `minion files push` had put the APK into the same folder. App install now finds the folder exactly the way the file copy does; the folder itself must be a real directory, never a symbolic link, for both.

## v0.35.0

**Android app: update it to scan.** The changes are in the Hub and the Android app. Nothing changed in the Worker's behaviour, the protocol, the access map, signed calls, the thin clients, the tray or the CLI (`workers_list` gains one optional field); Workers of v0.31 and later keep working with this Hub. **Scan QR code** needs the Android app of this release: once the Hub runs this release, Android Workers whose app updates are set to automatic install it by themselves (an app restart); a phone that joins for the first time installs this release's APK.

### Added

- **Every new invitation code is shown as a QR code too.** The answer of **Create the code** (Add worker) and of **Show code** (Invitations, with a password or a new sign-in at the identity provider) shows the code as a QR code of `<Hub address>/join#code=<code>`, drawn by the Hub (no outside service, no script library). The code is after the `#`: a browser that opens the address, as an ordinary camera app does, never sends it to the Hub, and `/join` only says to use the Minion app. Click the QR code to show it large in the middle of the screen, black on white with its quiet zone, ready to scan; Esc, a click or **Close** ends it. A code made with **Approve the Worker at once** carries a warning next to its QR code and in the large view from the start (without knowing the mode, the page shows no QR code).
- **One flow from scanning to approving.** Under the QR code a panel waits for the devices that use the code and switches by itself when one does (it asks the Hub every 2 seconds while the page is visible): **Approve this device**, with its name, platform, source address and the six words of its key to compare with the app's **Worker key words**, and **Approve** or **Reject** right there, without going to the Workers page and without a reload, so that the QR code of a code for several machines stays for the next device. The page closes the large QR code and moves to the panel when the first device appears; later devices are added below and announced, so nothing moves under the pointer. A device of a code that approves at once shows as joined; a used-up, expired or revoked code says so and its QR code is marked as no longer usable. Reject removes only a device that still waits for approval.
- **Android: Scan QR code.** On the start screen of a device without a Hub (beside **Use an invitation code** and **Sign in to a Hub**), on devices with a camera: tick the usage monitoring box, point the camera at the QR code and the app joins at once, with nothing more to confirm on the phone; the Hub page then asks for the approval. **Use the front camera** / **Use the back camera** switches cameras when the device has more than one. It uses the platform camera API and the ZXing decoder (no Google Play services); the code goes to the Worker on standard input like a typed code, the scan screen allows no screenshot and keeps no frame, and the app opens no links (only its own scanner reads these codes). Without the camera permission, or with a QR code that is not a Minion invitation, it says so; a camera that cannot be opened gives way to the next one; **Type the code** opens the usual form, and **Cancel** or Back never joins. An Android TV without a camera does not show it.
- `workers_list` names the invitation code a Worker enrolled with (`invitation_id`, the id of `invitation_list`, never the code), and `worker_remove` takes `only_pending`: it removes the Worker only while it still waits for approval, checked in the removal itself, and answers `conflict` for a Worker approved meanwhile (the page's **Reject** uses it).

### Fixed

- **Invitations page layout.** **Created by** shows the user's name instead of a cut-off user id; the uses ("0 of 1"), the code and a short name no longer wrap; **Show code** and **Revoke** sit side by side, and the note about signing in again at the identity provider is said once above the table instead of in every row; a code shown again with a password opens above the table, with its QR code, instead of inside the narrow Actions cell; the left rail's colour reaches the end of a long page (also in a full-page screenshot).
- **Add worker:** the answer of **Create the code** is no longer inside the create form.

## v0.34.1

The changes are in the Hub: nothing changed in the Worker, the clients (thin clients, Android app, tray, Claude desktop app), the protocol, the access map or signed calls, and Workers of v0.31 and later keep working. Every binary of this release is built with Go 1.27.5 and golang.org/x/net 0.64.0 (see Security): **Workers: update recommended for those fixes** (an HTTPS proxy in front of the Hub, or long-running HTTP clients), not for a change in behaviour. Once the Hub runs this release, Android Workers whose app updates are set to automatic install it by themselves (an app restart with no change); set them to manual before the Hub update to keep them on v0.34.0.

### Changed

- **The tables of Minion control are dropped (the removal release of the one access model).** Migration 0054 drops the master sessions, the acceptances ("accepts control from"), "accepts control from all Workers" and the session-bound nominations. It runs only on a database that carries the marker of the conversion: a Hub converted by v0.34.0 drops them at its first start. A database that skipped v0.34.0 is converted first, with the same code and check; when the check fails the Hub commits nothing, keeps the old tables, logs the differences and does not start, and v0.34.0 can still run that database on the old rules. A new database is marked converted when it opens; a restored archive that v0.34.0 converted loses the old tables in its staged copy, before it is installed. A backup is written before the migration, as for every migration.
- **`MINION_ACCESS_CONVERSION=defer`** (`access_conversion`) has no old rules to keep any more: a Hub whose database is not converted does not start with it, and it has no effect on a converted one.
- **Operations removed:** `control_set_master`, `control_set_accept`, `control_set_bound_master`, `control_check`, `session_control_list` and `session_control_set` (the Hub answers `unsupported_op`; use `grant_set`, `grant_bind`, `access_explain`, `grant_list`). `control_set_worker` has only `user_managed` and refuses a member it does not declare (`accept_all` gets `invalid_argument` instead of being ignored); `control_list` lists only the switch **People and API keys**; `access_matrix` sources have no `master` member and the result no `old_rules`.
- **The old decision paths are gone:** the session-control principal of call streams, the nomination leases of the verified lane (a prepared terminal now holds a lease only through grants tied to it, and the lease ends with the last of them also while grants by name of the session remain), the file authority of acceptances, the nominations and acceptances in the access maps, the session purge of nominations and acceptances, and the old-rules state of the Access page. The conversion and its check stay for a database that skipped v0.34.0.
- **Old pages removed:** `/access/control` (Minion control) and `/admin/session-control` lead to the Workers and the Grants of **Access**; the Worker page's Access panel no longer shows "Accepts master sessions from"; the admin overview card of Minion control is now **Access**.

### Security

- Built with Go 1.27.5 and golang.org/x/net 0.64.0 (with x/crypto 0.60.0, x/term 0.48.0, x/text 0.44.0 and x/sync 0.25.0, which it needs): the fixes of GO-2026-7049, GO-2026-7051, GO-2026-7052, GO-2026-7039 and GO-2026-7038 (net/http and its HTTP/2, IDNA, mime/multipart, encoding/json).

### Fixed

- **Access page: no htmx error in the browser console.** The summary of **Add access** inherited the form's `hx-disabled-elt="find button[type=submit]"` and htmx logged that the selector matched nothing.
- **A grant from every shared session of a Worker, or from everyone, read "In effect: unknown"** on the Grants list although it worked: the matrix now lists the sessions such a grant covers.
- **Every grant shows what it gives by itself.** `access_matrix` lists the effect of each grant the caller may see (`grants`: in effect, target sessions covered and reached, counted once each, or the first blocker): a grant that another grant outranks on every cell read "In effect: unknown", and a grant reached from two source sessions counted one target session twice. The matrix visits only the Workers a source's grants name, and a session that is a source only through a grant from its whole Worker or from everyone is a row only for the owner of that Worker and for administrators.
- **An active grant without a cell in the matrix names what blocks it** when the Workers say so ("Blocked: a Worker is offline", or "the session is not shared" for a target Worker that shares no session or not the named one) instead of "In effect: unknown". The imported grants to offline Workers showed this.

## v0.34.0

**Workers: update recommended (new session names reuse the lowest free minion-N).** The session naming fix below is in the Worker: a Worker that keeps an older version keeps its old counter and works on with this Hub. Everything else is in the Hub: the one access model changes nothing in the Worker, the clients (thin clients, Android app, tray, Claude desktop app), the protocol, the wire format of the access map or signed calls; Workers of v0.31 to v0.33 keep working with this Hub, and older Workers are decided by the Hub alone as before. Once the Hub runs this release, Android Workers whose app updates are set to automatic install it by themselves (an app restart); set them to manual before the Hub update to keep them on v0.33.x.

### Changed

- **One access model: master sessions become grants.** Everything a session reaches on another Worker is now a grant. At its first start the Hub converts the stored settings of Minion control, in one transaction and before it opens any endpoint ([how](docs/guides/access.md#upgrading-to-v0340-master-sessions-become-grants)):
  - a master session by name becomes one Control grant per Worker that accepted it (every shared session, or exactly the sessions a limited acceptance named), with the new **Pipe** box on;
  - a session-bound (Verified) master becomes the same grants, tied to its prepared terminal, without the Pipe box;
  - "Accepts control from: All Workers" becomes one grant per master session that exists at the upgrade; nothing is implied for master sessions or Workers that come later;
  - the file and app boxes of an acceptance become the boxes of those grants, exactly where they gave that master the action before; a 0.8 "limited" master becomes grants to exactly its remaining targets;
  - a master that gave nothing because its owner could not reach the target becomes a **suspended** grant (`converted_owner_rule`) for an administrator to approve or revoke;
  - between two owners a converted grant stands on the owner of the calling Worker, whose administrator role carried that reach before; the audit log records each converted grant (`grant.create`, actor `system`, `converted_from=master`, who nominated and who accepted), each setting not carried over (`access.convert_drop`) and a summary (`access.convert`).
  The conversion is checked before it commits: for every former master the Hub compares what it reached under the old rules with what its grants reach, and builds every Worker's access map to prove it fits. On a difference nothing is committed and the Hub keeps running on the old rules exactly as in v0.33.3, with the reason in the log. `MINION_ACCESS_CONVERSION=defer` keeps a database on the old rules for a start (an escape hatch). The Hub database moves to schema 0053.
- **No way back after the conversion.** A converted database never returns to the old rules: revokes stay final, and mistakes are fixed forward by editing, suspending or revoking grants. A backup from before the conversion restores into this release or later (it converts again to the same grant ids, and the withdrawal list deletes again what was revoked); restoring it into v0.33.x or older after a converted grant was revoked is not supported ([backup and restore](docs/guides/backup-restore.md#removals-and-revocations-are-final)).
- **The pipe box.** A Control grant from one named session can carry the box **Pipe** (administrators only, not on a grant tied to a terminal): the source then uses `pipe_send`, `pipe_read` and `pipe_wait` on that target without a call key, and the target's `pipe_accept_from` is not asked, as for a master session before. It is decided per call and per target; a call to any other target is decided by the call key or the bare identity as before. A `pipe_send` under a pipe grant names the grant in its audit row and counts as a use of it. The access map gives such a grant a second `control` rule, so Workers of v0.31 to v0.33 accept it unchanged.
- **Verified is a grant tied to one terminal.** `grant_set` takes `verified` to create grants already tied to the prepared terminal running now, and `grant_bind` (no longer deprecated) ties one grant, or with `grants` every grant of a session together, to the terminal running now; nominating terminals is gone. A tied grant ends when its Worker's enrollment key changes.
- **One Access page.** `/access` shows the Workers (what each shares, the switch **People and API keys**, which is about people and API keys and never about sessions, the grants that reach it), the Grants (Add access with several Workers under To, the boxes, the Pipe box, the tie, warnings such as "shares no session"), the matrix and **Why?**, which also answers for a whole Worker and for a session without any grant, names every blocker and lists every grant that covers a pair. `/access/grants`, `/access/why` and `/access/control` lead to their section. A session that holds no grant is refused with "this session holds no grant for another Worker; a person adds one in the Hub under Access".
- **Old operations refused.** On a converted Hub `control_set_master`, `control_set_accept`, `control_set_bound_master`, `control_check`, `session_control_list`, `session_control_set` and the `accept_all` member of `control_set_worker` answer `conflict` with a pointer (`details.replaced_by`, `details.page`) to `grant_set`, `grant_bind` or `access_explain` and the Access page; `control_list` shows only the switch People and API keys. They are removed in the next release. Broad reach can no longer be created with an administrator API key, only by a person in a browser session.

### Fixed

- **New sessions take the lowest free name.** On a Linux Worker with tmux, a new session without a name is `minion-N` with the lowest N that is free on the Worker now, instead of the next number of a counter that never went back: after a reboot ended `minion-1` (a session that was not kept), the next new session is `minion-1` again, not `minion-2`. A name is free when no session of the terminal has it, no kept session holds it (a kept session that is not running yet comes back under its name) and the saved share selection does not name it (in any mode, so a selection made for a gone session never shares a new one). The Hub tells the new session from the gone one by its tmux instance and, from its next look at the Worker (one poll, 1 s by default), treats it as new: control settings, grants and master nominations of the gone session do not carry over. An API key scoped to one session names it by Worker and name only, so it covers a new session under that name too, as it already did for a session you name yourself or a kept session that comes back: give such a key to the session you mean, and revoke it when that session is gone for good. Where the Hub cannot tell two sessions of one name apart (psmux and ConPTY on Windows, tmux on macOS, a tmux too old for instance ids) the Worker keeps the old counter and never hands out a number twice; it now also passes over a number whose name a kept session or the saved share selection holds. Sessions that keep running across a Worker restart were and are listed as before (the Worker never forgets or ends them; only a reboot ends tmux).
- **Workers page: session list layout.** In a Worker's expanded session list, the session code, the name, the state and the keep box sit side by side on one row; a long name (such as a Claude app session `app-<hex>`) wraps inside its own column instead of running under the code, and the link's tooltip shows the full name. On a row too narrow for all of them, the state and the keep box move to a line of their own.
- **A replaced session's grants stay ended across a Hub restart.** When a Worker reports that a session name is now another terminal (its tmux instance changed), the Hub stores the new instance and ends the grants and control settings made for the old terminal in one transaction. Before, a Hub that stopped between the two could restart with the new instance as known and accept a grant by name made for the old terminal again. A write that fails stays pending and goes with every later write of that Worker's sessions until one succeeds; grants made for the new terminal in the meantime stay.

### What owners and administrators check after upgrading

- **Access > Grants**: the rows marked "imported from Minion control". Revoke what is no longer wanted and set end dates where they fit; one revoke ends one pair.
- Suspended rows with the cause `converted_owner_rule`: approve (the grant then stands on you) or revoke.
- Verified coordinators: after the next restart of the prepared terminal, press **Tie all N grants of &lt;session&gt;** once.
- Scripts and agents that called the old `control_*` operations: use `grant_set` (in a browser session), `grant_bind` and `access_explain`.

### Documentation

- [Access](docs/guides/access.md) is the one guide for the model, the page, the flows, the refusals and the upgrade; [Minion control](docs/guides/minion-control.md) and [Session control](docs/guides/session-control.md) say what became of them. The agents guide, `minion llm-help` and the plugin skill describe grants only; security, backup and restore, file transfer, Android apps, the pipe and API keys follow. The catalog and the guides say "browser session" where they said "fresh sign-in": no sign-in age is checked.

## v0.33.3

Hub only: Workers do not need this update. Nothing changed in the Worker, the clients (thin clients, Android app, tray, Claude desktop app) or the protocol; they can stay on v0.33.2. The release still builds every asset so that installers that pick a version find a complete release. Once the Hub runs v0.33.3, Android Workers whose app updates are set to automatic install it by themselves (an app restart with no change); set them to manual before the Hub update to keep them on v0.33.2.

### Added

- **Shared token buckets.** Each token bucket on the Usage page has **Show to everyone on this Hub**: every signed-in user of the Hub then sees, read only under **Shared buckets**, the bucket name, its kind and its aggregate meters (the same meters a nomination publishes to Workers), never the owner's name, session names, folders, account labels or member ids. Buckets stay private by default, and private buckets stay private from administrators too; administrators can show their own buckets the same way. Other people's observations count only under their existing publication consent, whose text now names this third audience. New read operation `usage_shared_list`; `usage_bucket_set` takes an optional `visibility` (`private` or `hub`) on `save`, and `usage_bucket_list` returns it. Changes are audited as `usage.bucket.visibility`. The Hub database moves to schema 0052; going back to v0.33.2 needs the backup taken before the upgrade ([Usage](docs/guides/usage.md#show-a-bucket-to-everyone-on-this-hub-shared-buckets)).

## v0.33.2

### Fixed

**Claude desktop app (minion-app)**

- On macOS the app's Worker and its plugin servers meet at a socket in the short per-user folder `/tmp/minion-<uid>`, whatever `TMPDIR` each of them has; a long `TMPDIR` no longer keeps the Worker from starting. Right after the update, a Worker of the older version that a still-open window or Claude Code session keeps running is not reached: close them all once ([Troubleshooting](docs/guides/claude-desktop.md#troubleshooting)). The socket-path error on macOS names `TMPDIR` instead of `XDG_RUNTIME_DIR`.
- `minion_connect` accepts another spelling of the Hub address set by the plugin's option (a trailing slash, `wss://`), so a fingerprint can be added after `hub_not_verified`; the next step asks for the full address, with any path after the host.
- `registration_stopped` gives the step that fits the cause: a rejection is repeated for 15 minutes, an expired request can start again at once, a Hub without self-registration needs an administrator, and other causes are named in `detail`.
- `minion_status` and `minion_connect` show the Worker fingerprint (six words) from the first answer, to compare with the Hub's registration request, and the sign-in step says that the status shows the confirmation code after the sign-in.
- The sign-in and approval steps that `minion_status` and `minion_connect` give say when there is a code, that a Hub page needs a browser that reaches the Hub, and that self-approval needs a Hub user linked to the account that signed in.

### Documentation

- [Claude desktop app](docs/guides/claude-desktop.md) and the README: Cowork on this computer is the setup path, Duet is to be confirmed on your PC; the install steps follow the returned state; the approval paths, the Worker shared by all copies of the plugin under one OS user, the kept programs, and a Duet check that tests each grant with one direct `session_snapshot`.

## v0.33.1

### Fixed

**Access map (who can access a Worker)**

- When an API key or access grant is revoked while the Hub is preparing a request to a Worker, the Hub now waits for the Worker's updated access map and checks the request again before sending it.
- A request no longer reaches a Worker on an access map whose grant or API key has just expired; the Hub waits for the next map.
- A Worker that is busy with every operation slot still applies a new access map instead of being disconnected.
- When a new access map withdraws a running read, the caller is told "access withdrawn" at once, and the read's result can no longer reach the Hub afterwards.
- A Worker restricted to preview-only by its signed access map enforces that before it acknowledges the map.
- A Worker that refuses an access map stops using its previous map at once while the connection closes.
- Remote debug, Worker update and device-control disable requests from the Hub are checked against the current access map right before they act; a withdrawn worker_logs read ends at once.
- A file push is checked against the access map once more just before anything is written to the destination.
- Renaming a Worker now updates its name in the access maps of all connected Workers.
- A control acceptance that names the same session twice no longer makes the Worker's access map bigger.
- The Hub now records why a Worker refused a file push.
- `minion worker access log` now prints every row the Worker keeps (up to 1,000), not only the newest 100.
- The Hub no longer shows an acknowledged access map for a Worker connection that has just closed.
- `minion worker status` no longer cuts off the flags of access rules with long session names.

**Signed Worker calls**

- A Worker now refuses a signed `send_text` without Enter that the Hub allowed only as a submitted prompt (a Message grant) when the Worker's own access map would allow the text as sent; before, it pasted the text without Enter. The error reads "send the text with submit". A prompt at a Message grant is still submitted as before.
- The Hub now refuses a Worker's call whose signature is malformed (`caller_proof_invalid`) on both call paths, before any target, including older and thin Workers. Every write it refuses for a missing or malformed signature leaves a denied row in the Hub's audit log, with the calling session and the reason.
- A completed file transfer between Workers no longer shows the caller's signature, nonce and signed arguments in the Worker API and CLI JSON output.
- A Worker refuses a request from a Worker its access map does not list before reading its signature, so a malformed signature from such a Worker also leaves the local "forbidden" audit row of a write.

**Worker key renewal, reset and retirement**

- `minion worker up --new-key` no longer retires the working key when it then fails to complete: the old identity is kept aside and handed to the Worker service only after the old enrollment has ended.
- `minion worker up --new-key` no longer replaces the key while a registration of that key is under way; finish the registration or let it end, then run the command again.
- `minion worker up --new-key` replaces only the Worker identity you confirmed at its question, and the new key enrolls only with a Hub certificate the old enrollment would also accept.
- When the enrollment after `--new-key` fails, the message names the `--hub-fingerprint` to retry with; `--accept-usage` with the six-word Hub fingerprint now works with `--new-key`.
- Running `minion worker up --new-key` again to continue a saved registration retries a pending retirement of the old key.
- `minion worker reset` and `worker up --replace` now also tell the old Hub about a Worker whose registration was under way. Both refuse, with nothing changed, when an invitation-code enrollment and a registration of the key are under way with different Hubs.
- `minion worker reset` and the Worker service log no longer say that the old Hub removed or revoked a Worker when the Hub did not know its key. A repeated `minion worker reset` now tells the old Hub at once about a removal that an earlier reset could not deliver.
- The retirement of an old key no longer removes a different Worker when the key file came from another profile.

**Hub backup and restore**

- `minion hub restore` that stops before its end no longer leaves Workers with the offline time of the backup, so automatic removal cannot take a Worker that connected after the backup.
- Worker removals that `minion hub restore` replays from the withdrawal list now reach the configured audit log sinks, once.
- After a restore, a Worker removal replayed from the withdrawal list names the person whose removal went through, not an earlier attempt that failed.
- A Hub stop no longer waits on a stalled log sink when its last record of Worker activity fails.
- `minion hub restore` now refuses before replacing any file when both the existing database and the existing withdrawal list cannot be read.

**Self-registration, pre-registration and sign-in**

- A device sign-in refusal that arrives after the device sign-in's time is over now moves the registration to the Hub sign-in page instead of ending it.
- `minion worker up` no longer saves its Hub address when another run enrolled the Worker with another Hub while it ran; it stops and says so.
- When another run enrolled the Worker while `minion worker up` waited, the given Hub fingerprint is now checked against that enrollment with the start check's rule (the current key or a verified predecessor).
- A Worker no longer commits a registration or invitation-code welcome over a pending enrollment with another Hub that another run started meanwhile, and its saved Hub certificate memory never goes back to an older certificate.
- A device sign-in that finishes just after the Hub switched a registration to its sign-in page no longer files or ends the request, and a device sign-in whose filing was delayed past its time moves the request to the sign-in page instead of ending it.
- On Registration requests, if the owner you chose for a request disappears from the list after a live update, Approve now waits for a new choice instead of silently making you the owner.
- A Hub user who lost all Hub roles can no longer approve or reject their own registration request.
- On a Hub reached over plain http (not localhost), the Worker registration sign-in page now says that it needs an https address, instead of asking for confirmation again and again.
- The registration sign-in pages of the Hub can no longer be shown inside another site's frame.
- Device sign-in with a public OIDC client (no client secret) no longer sends an empty Basic password to providers that list only client_secret_basic.
- Showing an invitation code again after signing in at the identity provider no longer shows the code if the session was signed out or revoked meanwhile; the audit log records the refusal.
- With several identity providers, the tray asks again when a provider choice could not be delivered, and on Windows the old sign-in box closes when the registration ends.
- The tray's sign-in window now shows the address to open on its first line, so it is visible on macOS and Linux.

**`minion login`**

- `minion login` to the same Hub with a differently spelt address (for example a trailing slash) keeps the command's `--hub-ca-file` / `--hub-tls-pin` when it signs out the earlier sign-in.
- A Worker that resumed an interrupted pre-registration saves the Hub address, so it still connects after its next restart.
- `minion login` refuses an account that must change its password first, instead of giving it a permanent login key; change the password in the browser, then sign in again.
- `minion logout` keeps the login file and says so when the Hub does not confirm the revocation. That happens when the key was revoked, and also when your account has no access at the moment, in which case the key works again once access is back.
- A pre-registered machine whose request ended while it was offline stops and asks for a new code, instead of starting a new sign-in under the old code.
- A first install that was interrupted after the Hub received the Worker key now finishes its pre-registration when the Worker service starts, even when the Hub address was not saved yet.
- A late answer to one invitation-code exchange no longer deletes the recovery record of a newer exchange with the same Hub.
- `minion login` to another Hub signs out the earlier sign-in using the earlier Hub's own certificate trust, not the `--hub-ca-file` / `--hub-tls-pin` given for the new Hub.
- `minion login` and `minion logout` run at the same time on one computer no longer leave a valid login key behind.
- The Hub checks an invitation code's and a pre-registration's expiry against the time after it gets its database lock, and the approval deadline counts from that time.
- Docs: the pairing guide says what a v0.27 Worker shows for a pre-registration code; the guides and `minion login --help` say exactly when the saved sign-in applies.

**Claude desktop app**

- Claude app: minion_connect accepts the Hub fingerprint the Worker was checked with after the Hub rotated its key; when a kept registration belongs to one Hub but the saved address names another, minion_connect with the registration's Hub fixes the saved address.
- Claude app: when another conversation sets another Hub address, minion_status no longer shows the old Hub's sign-in or approval under the new name, and tool calls wait until this conversation is attached to the Worker of the new address.
- Claude app: minion_connect with the Hub's fingerprint in other letter case or separators, or for a Hub trusted by its certificate, gives the normal status instead of the advice to delete the Worker; a registration that stopped keeps its Hub, and connecting to another Hub is refused with the way out instead of leaving a Worker that cannot register.
- Claude app: an older plugin build no longer restarts a newer Worker with its older program; a newer build with another Hub address takes over even when it started earlier.
- Claude app: at most 48 conversations attach to the app's Worker at once, so its status and tool calls keep answering.
- Claude app: minion_connect stops only the Worker it inspected, never one another conversation started meanwhile.
- `minion worker status --state-dir <the app's .minion-claude-app folder>` shows the Claude app Worker's live status and who can access it.

**Installers and guides**

- The Linux installer now shows an existing Worker and asks whether to replace it, unless `--replace` or `--keep` is given, and it no longer says the Worker was set up when the existing one was kept. It still installs the program before that question.
- The Windows installer puts its install folder first on your PATH, so an older Minion folder on PATH no longer starts the old `minion.exe`.
- `minion worker up --server ...` without `--replace` or `--keep` (for example from the tray) and without a named state folder now stops with nothing changed when the installed Worker keeps its state in another folder, instead of setting up a second Worker beside it. It names `--state-dir` and `--replace`/`--keep`.
- The Docker Worker guide now has its own steps for starting without an invitation code, a `docker run` example without Compose, and the step for updating a v0.14.0 join-token Compose file.
- The README says how to use Minion from the Claude desktop app (Cowork, Duet).
- The tunnel guide explains that a Worker that checks the Hub by its key needs the sign-in page at the same address.

## v0.33.0

### Changed

- **Unsigned Worker calls are refused.** A Worker can call another Worker, or itself, through the Hub only with the signature of its calls that v0.32.0 brought: the Hub relays no call of a Worker without it and answers `caller_proof_required` ("update the calling Worker"), and a Worker refuses every request that names a calling Worker and carries no signature, whatever its access map and the Hub say. Requests the Hub makes on its own, calls the Hub answers itself, and requests of people and of API keys that are not bound to a Worker are not affected. A Worker older than v0.32.0 can still be reached, and so can the thin Workers; update it to call again. A Worker of this release accepts no request of another Worker at a Hub older than v0.32.0 (which does not pass signed calls on): update the Hub first, and do not roll the Hub back below v0.32.0 while Workers of this release run. See [security](docs/security.md#signed-worker-calls).

## v0.32.0

### Added

- **Signed Worker calls.** A Worker signs every call it makes that can reach a Worker, a call to itself included, with its identity key (signature purpose `call-proof`): the proof covers the calling Worker, the target Worker, the operation, the calling session and the exact bytes of the arguments, with a nonce that is new for every attempt. A target given as text is resolved by the Hub first (new call operation `target_resolve`, on a Worker's call stream only). The Hub passes the proof and the signed arguments on unchanged to a target of this release, with its own members beside them (`hub_args`), and every access map says whether a Worker signs its calls (`signs_calls`). The target checks the proof with the caller's key from its access map before the map decides, and refuses a missing, wrong or repeated proof with `caller_proof_required`, `caller_proof_invalid` or `caller_proof_replayed` (it keeps the nonces it accepted for 10 minutes, in memory only). So the Hub cannot attribute a call to a Worker that did not make it, move it to another target, session or operation, or change a signed argument; it can still list any key in a map. A signed call carries what an unsigned one carries today, less the few hundred bytes of the proof in the 1 MiB frame; retries of writes behave as before. Workers of older releases do not sign, and their calls are still accepted in this release; **the next release (v0.33.0) refuses calls of Workers that do not sign**, so update every Worker to this release first. Older targets, the thin Workers and a Worker at an older Hub work as before. New Worker feature `call.sign`, welcome member `call_sign_v1`. See [security](docs/security.md#signed-worker-calls).

## v0.31.0

### Added

- **Each Worker decides who can access it: the access map.** For every approved Worker the Hub computes an access map from the records it decides with (owners, roles, grants, master nominations and acceptances, API keys, preview-only): the Workers whose calls may reach it with their rules, the people with what each may do, and every live API key with what it may do there. The Hub signs the map with its operational key (signature purpose `policy-map`) and sends it right after the welcome and about a second after any of these records changes; it routes nothing to the Worker before the Worker acknowledged its current map. A Worker of this release verifies the signature before it reads the map, keeps the map in memory for its connection, refuses with the retryable `not_ready` until the first map arrives, and decides every request of the Hub by its map before anything else: what the map does not allow is refused with `forbidden`, also when the Hub sent it; the Worker's own rules still apply. Every new map decides the running requests again: a read or a stream whose access was withdrawn ends with `forbidden`, reason `access_withdrawn`; a write past its last check finishes. A revoked or expired API key is refused while the other keys of the same person keep working. A pending Worker gets no map and is in none. Workers of older releases and the thin Workers announce nothing and are decided by the Hub alone, as before; a Worker of this release at an older Hub works as before. New Worker feature `policy.map`, welcome member `enforcement`, frames `policy.map` and `policy.ack`. Hub migration 0051, Worker migration 0017. See [security](docs/security.md#who-can-access-a-worker-the-access-map).
- **Who can access this Worker.** `minion worker status` shows the access map the running Worker holds: the Workers with their rules, the people and the API keys. `minion worker access log` prints the Worker's log of its access maps: one row for every map that changed who can access it and for every map it refused, with the time, serial, hash, the Hub's signature and certificate serial (the newest 1000 rows are kept). The Worker page of the Hub shows its owner and administrators **Who can access this Worker**: the map the Hub would send now and the serial the Worker acknowledged (new read operation `worker_access_get`).

## v0.30.0

### Added

- **A new key for a Worker: `minion worker up --new-key`.** It asks first on an enrolled Worker, ends the enrollment, retires the old key at the Hub the Worker is enrolled with (the Worker service asks again while that Hub cannot be reached) and enrolls the new key with an invitation code or a registration. It replaces `minion worker pair --new-code`. See [renew the key of a Worker](docs/guides/pairing.md#renew-the-key-of-a-worker).
- **Automatic removal of offline Workers (off by default).** With the Hub setting `worker_auto_remove_offline_days` (**Administration > Hub settings**, `MINION_WORKER_AUTO_REMOVE_OFFLINE_DAYS`; `0`, the default, is off) the Hub removes, once an hour, every Worker that has not been connected for more than that many days, exactly as a removal by hand: tombstone, withdrawal list, audit record with the actor `system`, and the signed revoke when the Worker comes back, after which it must be reset and enrolled again. Only the time while the Hub runs counts: at every start the Hub moves each Worker's last-seen time forward over the time it did not run, so a Worker that was connected when the Hub stopped, with or without notice, is not removed for the Hub's downtime. Hub migration 0050. See [after pairing](docs/guides/pairing.md#after-pairing).

### Changed

- **`minion worker reset` and `minion worker up --replace` tell the old Hub.** Before the old identity is deleted it is kept as a pending revocation, and the command asks the old Hub to remove the Worker (`worker_retire` with the reason `reset` or `replace`, recorded in the audit log). When the Hub cannot be reached the reset goes on, the command says so, and the Worker service repeats the request until the Hub answered.

### Removed

- **The pairing code.** A Worker no longer shows a code to type into the Hub: `minion worker pair`, `minion worker join`, the pairing code of the Worker service and of the Android app, the form of the Add worker page that took the code, **Re-issue pairing** and `minion hub worker repair-pairing` are gone, and the operations `pairing_claim` and `worker_pairing_reissue` answer `unsupported_op`. The Hub refuses the handshake mode `pair_code`: `minion worker pair` of an older Worker fails at the first message. Workers paired with a code before the upgrade reconnect as before. Hub migration 0049 drops the tables of the pairing codes.
- **The join token.** `--join`, `MINION_JOIN` and `MINION_JOIN_FILE` are unknown to `minion worker up` and `minion worker run`, the installers refuse `--join` (`install.sh`) and `-Join` (`install.ps1`), and the Android app no longer takes a join token. A Worker (`minion worker run`, `minion worker up --foreground`) in a container of an earlier release that still sets `MINION_JOIN` or `MINION_JOIN_FILE` and names no server (or an empty one in its config file) keeps the Hub it is enrolled with; the token is not read. A foreground Worker whose command still contains `--join` stops after its update: start it again with `minion worker up --foreground --server <Hub address>` (see [the pairing guide](docs/guides/pairing.md#what-was-retired)). `--invite-key` and the infrastructure key file stay.
- **Reusable invitation keys.** Hub migration 0049 revokes every reusable invitation key a person made; the row of the infrastructure key file and the one-time keys for small devices stay. See [what was retired](docs/guides/pairing.md#what-was-retired).

## v0.29.0

### Added

- **Register a machine from the browser first.** A person opens the Hub's public page `/register`, may type a name for the machine, and chooses **Sign in and get a code**: the Hub's normal login with an identity provider through which Workers may register, with the same domains and settings as a registration by a sign-in, and no Hub account needed. The answer shows a code once with the command `minion worker up --server <Hub address> --code <code>`, to be run within 1 hour; no Hub session is made, and no operation of the API, the command line or MCP makes such a code. On the machine the code checks the Hub like an invitation code and turns into the registration request of the account that signed in: the Worker prints `Pre-registered by <account>.` with the confirmation code and waits under **Registration requests** for the approval. A Worker older than v0.28.0 is told to update before the code is used, and the code stays usable. See [register a machine from the browser first](docs/guides/pairing.md#register-a-machine-from-the-browser-first).
- **Sign in the command line: `minion login`.** `minion login --server <Hub address>` shows an address, a code and a QR code: the identity provider's device page, where the person signs in on any device, or, when device login is not set up or fails and on a Hub with local accounts only, the Hub page `/login/cli/<id>`, where a browser that is signed in to the Hub types the code and chooses **Sign in this command line** (or **Not mine**). The Hub decides as at its browser login, whatever the settings of Worker registration, and gives the command line a login key: an API key with the person's own rights, named after the computer, with no expiry, kept in a private file of the user's configuration directory (`minion/login.json`, mode 0600) and never printed. Commands and `minion mcp` use it when neither a Hub address nor `MINION_API_KEY_FILE` is set. The sign-in lasts until `minion logout`, which revokes the key and deletes the file, or until the key is revoked on the **API keys** page, which lists it with its device; a sign-in on another computer never ends it, and `minion login` again signs out the key of its own file. Verified TLS to the Hub is required. New public, rate-limited endpoints `POST /api/v1/auth/cli/start` and `POST /api/v1/auth/cli/poll`; `apikey_list` shows a key's `origin` and `device_label`. Hub migration 0048. See [sign in the command line](docs/guides/api-keys-and-mcp.md#sign-in-the-command-line-minion-login).

## v0.28.1

### Added

- **The Minion app plugin of the Claude desktop app** (`minion-app` in the marketplace `patrick-1984/marketplace`, for Windows and macOS): Cowork, Duet and Claude Code on that PC work with your Minion sessions. Install it in **Customize > Plugins** and tell Claude your Hub's address: its tool `minion_connect` keeps it (with the Hub's fingerprint when the PC cannot verify the Hub's certificate) in `~/.minion-claude-app/config.json`, and the app's Worker registers like every Worker without an invitation code: `minion_status` shows the sign-in address and code, then the account and the confirmation code, and an approver approves it under **Registration requests**. The plugin holds no program: its launcher downloads the release archive of the Minion version it is pinned to and refuses it unless it matches that release's signed `checksums.txt`; later starts need no network. The app is a Worker of its own (`<computer>-claude`, own key in `~/.minion-claude-app`), granted under **Access > Grants** from "Every shared session on a Worker". Ten tools: `minion_status`, `minion_connect`, `workers_list`, `sessions_list`, `session_snapshot`, `session_capture`, `send_text`, `send_keys`, `answer`, `set_task`; the write tools are on and the Hub decides every call by the grants. Its sessions are the app's connections (`app-1a2b`), not its conversations. The Hub stays internal: the only connection is the Worker's outbound one. Online only while the app is open, updated with the plugin; no pipe, files, app install, usage figures or new sessions. The classic chat ignores a plugin's local server. What its tools read goes to Anthropic with the conversation. See [Claude desktop app](docs/guides/claude-desktop.md).
- The Hub's registration page lets the person choose the identity provider when the Hub offers several and the Worker leaves the choice to the page (the Worker of the Claude app, which has no screen of its own); other Workers choose as before.
- `managed_host` takes the value `claude` (set by the plugin's launcher only). A Worker announces the safeguard features of `answer`, `pipe_send` and `send_text` only with those operations (every normal Worker has them). The local status of a Worker names it (`name`).

### Fixed

- **Registration decisions under the write lock.** Approval and rejection of a registration request read the decision time once the database write lock is held, so a decision that waited past the request's deadline is refused, and a rejection checks the caller's current admin role or identity link in the same transaction, as the approval does.
- **A provider changed during a sign-in.** A registration sign-in counts only while its identity provider still has the same issuer, client and TLS trust settings (CA file, insecure flag), and the provider, the e-mail domain (or the rule for local Hub accounts) are checked again when the request is filed; a change made meanwhile refuses the sign-in and the request keeps waiting for another one.
- **Device sign-in that outlives the Hub's 15 minutes** changes to the Hub page with its own 15 minutes instead of ending as expired.
- **Device sign-in with a provider that takes only HTTP Basic client authentication** (its discovery names `client_secret_basic` and not `client_secret_post`): the device request and the polls send the client secret in the header.
- **A filed registration reconnects while the sign-in queue is full**: the pending limits before the key work apply only to keys that still need a sign-in.
- **Registration requests:** a live refresh of the list keeps the owner an administrator chose for a request.
- **Registration page without Fetch Metadata or Referer** (referrers turned off on a plain-HTTP Hub, or a proxy that rewrites Host): the sign-in no longer loops back to the page; a start link to click, bound to the browser by a SameSite=Strict cookie, starts it.
- **One pending Hub per Worker profile.** Two registrations that run at the same time on one profile no longer overwrite or delete each other's resume record (the second stops), a registration does not start while an invitation code exchange waits for its welcome (also at the same address), and a code exchange does not start while a registration waits at another Hub.
- **`worker up --replace` without a terminal** waits at most 31 minutes for the new Worker's sign-in, then restores the old Worker; a registration that another run's enrollment overtook saves nothing when that enrollment is at another Hub or at a Hub whose key does not match `--hub-fingerprint`.
- **Windows `BROWSER`** is used only when the program search finds an `.exe` file for it (never a batch file such as `x.exe.bat`), which is then started by its path. The invitation code exchange ignores a revoke that the connection's Hub key did not sign, as the registration does.
- **Tray:** the sign-in window asks which identity provider to use when the Hub offers several; on Windows a newer sign-in text replaces the open message box, which has **Open in browser**; on Linux and macOS a tray started from a terminal no longer makes `worker up` wait for the sign-in on that terminal.
- **Docker Compose without a code:** the guide and `worker.yaml` say how the Worker registers by a sign-in (no `MINION_CODE_FILE`, command `worker up --foreground --register`).

## v0.28.0

### Added

- **A Worker registers itself by a sign-in.** Without an invitation code, `minion worker up --server <Hub address>` and Enter at the code prompt (or `--register`, also without a terminal; `--no-browser` only prints the address) register the Worker at the Hub's identity provider. When the provider allows the device grant for the Hub's application, the machine shows the provider's address, a sign-in code and a QR code, and the Hub runs the sign-in with its existing OIDC client (RFC 8628): the machine never talks to the provider and never holds a token. When device login is not set up or fails, the machine shows the address of a Hub page instead, where the person signs in through the Hub's normal OIDC login (or with a local Hub account on a Hub without OIDC, setting `registration_local_accounts`). After the sign-in the machine asks nothing: it shows the account and a confirmation code and waits for the approval; the service takes the request over, and `minion worker status` shows it. Only an account with a verified e-mail address in a domain the administrator allowed for the provider registers (**Identity & sign-in**, **Domains allowed to register Workers**, operations `oidc_registration_policy_list` and `oidc_registration_policy_set`, or `MINION_OIDC_REGISTRATION_DOMAINS`); a machine that has not signed in appears nowhere. The tray (**Sign in**) and the Android app (**Sign in to a Hub**, also on Android TV with the QR code) do the same. New handshake mode `register`, Worker feature `register`, Hub migration 0047, Worker migration 0016. See [register a Worker by a sign-in](docs/guides/pairing.md#register-a-worker-by-a-sign-in) and [OIDC](docs/guides/oidc.md#workers-that-register-themselves).
- **Registration requests.** A new menu lists the requests that wait for approval, with a count badge and, for administrators, a notice line on every page; both refresh themselves (event `registration_request`, to administrators only). An administrator approves with one click; the owner is the Hub user the account is linked to, or the approving administrator, who can choose another user. A user approves only their own request, by typing the confirmation code the machine shows; five wrong codes leave the request to an administrator. The registration page of a request has the same controls for a user who may approve it. A request waits `registration_pending_days` days (7 by default) and one account holds at most `registration_max_open_per_identity` open requests (5 by default). Operations `registration_request_list`, `registration_request_approve`, `registration_request_reject` (API, command line, MCP).
- **A Hub without a trusted certificate needs its key for a sign-in.** A Worker registers only with a Hub it can check: a certificate this machine trusts for the Hub's address, or the Hub's key given with `--hub-fingerprint` (its six words or 52 characters, from `minion hub identity --words` on the Hub host). The tray's Connect dialog and the Android app's sign-in and invitation-code forms have an optional **Hub key** field for it. A Worker that checked the Hub by its key shows a Hub page address only at the Hub address it was given (set `MINION_PUBLIC_URL` to that address when the Hub's pages use another one). The `register` handshake mode uses the hybrid X25519 + ML-KEM-1024 key exchange like every other mode. The registration page takes a local Hub password only over HTTPS.

### Changed

- **Enter at the code prompt of `minion worker up` signs in** instead of pairing with a pairing code (`Invitation code (press Enter to sign in instead):`); without a terminal the command names `--register` beside `--code -` and `MINION_CODE_FILE`. `minion worker pair` still pairs with a pairing code.

### Removed

- **The Pairing requests panel and its operations.** The Workers page and the Add worker page no longer list Workers that wait with a pairing code, and `pairing_requests_list`, `pairing_request_admit` and `pairing_request_reject` answer `unsupported_op`; both pages link to **Registration requests**. A pairing code is still entered under **Add worker**.

## v0.27.2

### Fixed

- **Restore over a damaged database.** `minion hub restore` carries on over a database whose withdrawals cannot be read only when the data directory already had its withdrawal list before the restore; a list that the failed attempt created is removed again, and a list that cannot be read or written replaces nothing. A Hub that never withdrew anything now has its list (empty) from its first start, so such a restore works for it too.
- **A code retired by a wrong confirmation stays retired after a restore.** The retirement (a wrong guess on a code for one machine, the 1000th on a code for several) is written to the withdrawal list like a revocation.
- **Invitations page:** a used-up code whose uses a restore took back from the withdrawal list is listed as used, not active.
- **`minion worker up --server <another Hub>` without a code** on a Worker enrolled with another Hub stops before anything is saved or restarted, as it did with a code (the installer's command without the code in the shell history ran so and left the Worker with the old Hub's key and the new address). For the same Hub at a new address use `minion worker config set server <url>`.
- **Concurrent enrollments with a code:** the first Hub root an enrollment authenticated stays the only one the Worker accepts; a second `worker up` running at the same time that authenticated another root stops before it sends anything.
- **Show code with the identity provider** shows the code only while the Hub session that started it is still valid; one signed out or revoked meanwhile shows none.
- **Tray: Connect to a Hub...** enrolls a Worker that was never set up (it passes `--non-interactive-share all`, as the Android app does) instead of stopping for a sharing choice.
- **Docker Compose with a code:** the installer's `--compose` takes `--server` and `--code` (the code on the disposable container's standard input), and the code's answer on the Add worker page shows the Compose command again.
- **Post-quantum key exchange, follow-ups.** The Worker and the Hub refuse a hello in which a member name that reads as `kem_ct` or `kem_w` (escaped, in another case) is not spelled exactly so or appears twice, as the thin Workers now do, so both sides always read the same key exchange. Thin Worker 0.1.0-preview.3 (prerelease `thin-v0.1.0-preview.3`, the ESP32 installer's new default) decapsulates the Hub's ML-KEM ciphertext only after the Hub's signature verified; its Linux build rebuilds when a vendored source or a test vector changes.
- **A code at a v0.26.0 Hub:** that Hub closes the connection without an answer; after its retries the Worker now says that a Hub older than v0.27.0 must be updated for invitation codes (or to check the address and network).

## v0.27.1

### Added

- **Hybrid post-quantum key exchange in the Worker handshake.** The Worker's encrypted channel to the Hub (AD-6) now combines X25519 with ML-KEM-1024 (FIPS 203): the Worker sends a fresh ML-KEM-1024 key in its hello (`kem_w`), the Hub answers with a ciphertext (`kem_ct`), and the channel keys come from both secrets (and the code's CPace key in the code modes) under new labels (`minion-hs-v2`). Traffic recorded today stays secret against a future quantum computer also where the outer TLS is classical, ends at a reverse proxy or is inspected. Both members are in the signed transcript, so they cannot be removed on the way without failing the handshake. On by default in every handshake mode, with no setting. An older Hub ignores `kem_w` and an older Worker sends none: both keep working with the classical key exchange, and protocol 3.0 is unchanged. The thin Workers (ESP32, OpenWrt) send `kem_w` too, with the vendored mlkem-native 2.0.0 (portable C, Apache-2.0 OR ISC OR MIT), from thin Worker 0.1.0-preview.2 (prerelease `thin-v0.1.0-preview.2`), which the ESP32 installer now installs by default.

## v0.27.0

### Added

- **Invitation codes: a Worker joins a Hub with one line.** **Workers > Add worker > Invite with a code** makes a code like `MN-7K3Q-9FXT` and shows the line to run on the new machine, `minion worker up --server <Hub address> --code <code>`, with a copy button and the installer commands of the Hub's release that pass the code on. Without `--code` the command asks for the code on the terminal (also when its standard input is a pipe); `--code -` reads the first line of standard input and `MINION_CODE_FILE` a private file; `MINION_CODE` is refused. The code is the password of the existing CPace exchange (new handshake mode `enroll_code`, Worker feature `enroll.code`): it never travels, the Worker pins the Hub that knew it (Hub check `code`) and keeps it in memory only. A Worker that joined with a code is pending until approved. Each invitation has a validity (1 hour by default; a user up to 1 week, an administrator any value or unlimited), a number of machines (1 by default; at most 100, an administrator 1 000 000; a code for several machines has the long form `MN-XXXX-XXXX-XXXX`), a kind (private, or infrastructure for an administrator) and, for an administrator, **Approve the Worker at once**. A wrong code retires a code for one machine; a code for several machines is retired after 1000 wrong guesses. A lost answer is repaired by running the same line again; after 24 hours `worker_enrollment_reissue` issues a code for that one Worker key. A rotation of the Hub's master key retires every code. Hub migration 0046, Worker migration 0015. See [adding a Worker](docs/guides/pairing.md#invite-a-worker-with-a-code).
- **Show an unused code again.** The **Invitations** page lists the codes by their first four characters, never the code; **Show code** shows an unused code again to its creator or an administrator after a new sign-in made for that invitation every time (the password typed again, or the identity provider's sign-in again), never to an API key (operation `invitation_reveal`, audited).
- The tray's **Connect to a Hub...** and the Android app's **Use an invitation code** ask for the Hub address and the code and hand the code to `minion worker up` on standard input. The Compose example enrolls with a code in a private file (`MINION_CODE_FILE`).
- **A removal is final, also after a restore.** The Hub keeps a withdrawal list, `withdrawals.log` in its data directory: every removed Worker (with its key), every revoked API key, grant and invitation and every use of an invitation code or one-time key adds a line before it takes effect, and a withdrawal whose line cannot be written fails. The backup does not hold the list and `minion hub restore` never replaces it: the restore ends by applying it to the restored database and prints what it applied, and the Hub applies it at every start before it serves. A Worker removed after the backup, also one that the backup never knew, gets its tombstone again and the signed revoke when it connects; what was revoked after the backup is revoked again, and the uses of a code or one-time key after it count again. A missing list is built from the database. There is no option and no extra step. Take the file along when the Hub moves to another machine, and do not roll a Hub back below this release after a removal. See [backup and restore](docs/guides/backup-restore.md#removals-and-revocations-are-final).

### Changed

- **The invitation operations are the code forms.** `invitation_create`, `invitation_list` and `invitation_revoke` make, list and revoke invitation codes (arguments `label`, `worker_name`, `validity`, `max_uses`, `kind`, `approve_at_once`; the answer of `invitation_create` holds the code and the line to run); the key forms (`mode`, `ttl`) are gone without an alias. No operation of the API, the command line or MCP makes an invitation key.
- **One-time keys are for small devices only.** The Hub page still makes a one-time key, under **One-time key for a small device (ESP32, OpenWrt)**, and lists and revokes keys on the Invitations page; the thin Workers enroll with it as before. The Hub refuses a one-time key to a Worker that announces `enroll.code` (a Worker of this release), with "use an invitation code". Invitation keys made before this release, one-time and reusable, keep enrolling until they expire, are used up or are revoked, and the infrastructure key file works as before.

### Removed

- **Reusable keys and join tokens are no longer made.** The Add worker page has no "Add a Worker in one step" join command (`mnj1-...`) any more, and the Invitations page no form for invitation keys. `minion worker up --join` and `--invite-key` still accept a token or key made before this release, as long as it holds a reusable key: a one-time key is refused to a Worker of this release.

## v0.26.0

### Changed

- **Grants are saved in one step, and the file and app boxes work from an ordinary session.** The boxes **Receive files from target** (`files_pull`), **Send files to target** (`files_push`, needs Control) and **Install apps** (`apps_install`, needs Control) are saved with the grant when it is created; no bind, no master, no lease and no second submission are needed (the two failing cases of the Add grant form: one target session, and every shared session of the target Worker). `file_list`, `file_pull`, `file_push`, `app_install` and `app_install_status` from an ordinary session are decided by the same rule as every other call: one live grant or one applicable master acceptance that covers this caller, this target and this action. A running transfer and its commit are decided again by that rule, so a revoke stops it. Master acceptance boxes count for the nominated master sessions on any lane, on limited acceptances too; a box that was on before this version keeps its old bound-master restriction until it is switched off or switched on again.
- **Many-to-many grants.** `grant_set` takes `source_scope` (`session`, `worker` for every shared session of the source Worker including later ones, `everyone` for every shared session of every eligible Worker, administrators only) and `targets[]` (several named sessions or Worker-wide targets): one grant per target is created in one transaction, all or nothing, with one request receipt, and the answer names `created_ids`. A request without them keeps its meaning and its answer. A named target or source keeps its session-replacement fence; Worker-wide and everyone selectors include sessions shared later, and an unshared calling session never matches them. Every pair stays cross-Worker. The access matrix and **Why?** report the same scopes. The audit records the selector at create (`*` for everyone, `<worker>:*` for a whole Worker) and the actual caller at use.
- **Hub web UI: one Add grant form, saved with one button.** **Access > Grants > Add grant** asks **From** (one session, every shared session on a Worker, or Everyone for administrators), **To** (one or several sessions grouped by Worker, or every shared session on one Worker), the level (View by default) with the three boxes directly beneath it (all off; "Requires Control" beside Send files and Install apps below Control; Install apps only for Android targets, naming the device), **Until** and **Note**. A live sentence says what will be saved ("wb-2 can control minion-5 on home-pc and receive and send files."); **Add grant** saves it once, closes the form and marks the new rows. The second **Confirm and add** submission is gone; a refusal stays in the form with every choice kept. The **Grants** list shows **From · To · Access · State · Until**, with Everyone and Worker-wide scopes spelled out, the boxes that are on, what is in effect, and who decided, the note and the history under **Details**; **Edit** sets the level and the same three boxes. On **Access > Minion control** every actual acceptance, whole-Worker or limited, has the same three boxes (a limited acceptance keeps its exact session list). The guides for access, file transfer, Android apps and session control describe the one-save flow.
- `grant_bind` is deprecated and no longer part of setting up a grant; a grant bound before this version keeps its incarnation as a restriction (Hub migration 0045 rebuilds `session_grant` with an explicit `source_scope`).

## v0.25.0

### Added

- **Install other apps on an Android Worker without adb** (`app.install.v1`). Copy an APK into the app's Minion files folder with `minion files push`, then run `minion apps install --target <android-worker> <path> [--allow-new]`; `minion apps status` shows readiness, the last attempt and the APK files. The Worker confines the path to Minion files (no symbolic links, regular file, at most 512 MiB) and hands the SHA-256 to the app, which checks package, version and signer (no downgrade, same signer as the installed app, `--allow-new` for a new app, never Minion itself) and streams the APK into a PackageInstaller session against that digest. A first install needs one press of **Install <app>** on the Minion screen (D-pad, TV) or its notification; updates of apps Minion installed are silent on Android 12 and newer. New ops `app_install` (write) and `app_install_status`, the MCP tools of the same name, a form on the Hub's Android Worker page, and the action `app_install`: owners and administrators hold it, an API key only when its scope names it, and sessions of other Workers only through a verified Control grant or master acceptance with the new flag `apps_install` (default off, never implied by `files_push`). In a session, `minion apps install` and `minion apps status` (and the MCP tools) without a Hub API key go through the local Worker, which sends them on the master lane for a verified session (welcome flag `app_install_v1`, local socket feature `app.install.forward`); a claimed source is refused with a message that says how to get a verified one. Administrators set `apps_install` of a master acceptance on **Access > Minion control** (box **may install apps**, audited with `control_set_accept`). A preview-only Worker drops the action, and the Worker refuses an install that does not come through the Hub. Every request is audited with package, version code, signer SHA-256 and outcome. See [Installing Android apps](docs/guides/android-apps.md).

## v0.24.3

### Fixed

- **`minion mcp` on the local control socket: a session named like a session code (`2024-11`) needed a `worker_id` under a standing allow rule.** Only the Hub resolves session codes; on the local socket (no Hub, no `--hub-worker`) such a name is a session of the local Worker, and the gate now judges it as one.
- **`minion mcp`: an allowlist path whose directory is a file (ENOTDIR) refused every targeted read** although no allowlist can exist there; it now counts as no allowlist. A file that exists but cannot be read, or a directory that cannot be searched, still refuses (fail closed).
- **`minion mcp`: a re-enrolled local Worker was judged by its old id** for the life of the server; the gate now asks the local Worker for its id on every call that needs it.
- **Hub: a Worker's hidden-sessions choice could be stored for its previous owner.** `worker_hidden_sessions_set` checked the owner and wrote in separate steps; the owner is now checked again in the write's transaction, and a reassignment in between answers conflict ("the Worker changed owner; try again") with nothing stored. An administrator's choice (manage) is unchanged.
- **Hub: the audit row of a REST write into a command shell did not name the grant.** Like the call stream, the REST path now adds `command_shell=<grant>` to the audit detail (and names the grant when no other is named).
- **Worker: a busy answer that came before the write of the turn returned was lost.** The sender recorded the send after the write, so a fast Hub's busy answer was overwritten: the turn was held until the ack timeout (10 s) instead of the `retry_after_ms` the Hub named. The send is now recorded before the write (the flake of `TestBusyWaitIsBounded`).
- **Worker: a local master process could be taken for dead when a signal interrupted the liveness check.** The pidfd poll returned EINTR (the Go runtime preempts with SIGURG) and that counted as an exited process; the poll is now asked again (the flake of `TestMasterBrokerUsesTheSocketProcess`).
- The test Hub of the connector tests now ends a connection that is stopped right after its welcome, before it has its session (the flake of `TestReconnectsWhenTheHubRestarts`).
- The Hub's pairing service reports a waiting Worker as pending only once its pairing row is read, so a test that waits for it no longer meets a row that is not written yet (the flake of `TestAPendingWorkerThatClosesItsConnectionIsDroppedAndItsIdIsFree`).

## v0.24.2

### Fixed

- **Android self-update failed on a real device: "the update cache is not safe to use: /data is owned by uid 1000".** The update-cache check trusted only root and the app's own user as owners of the parent directories, but Android creates /data as system:system 0771. The check now also trusts the Android system user (owner and group, never writable by others) on Android only.
- **A reconnect request right after the Worker connected was lost** (v0.24.1): the stale request was cleared after the connected state was published, so a request in that window answered "probing" but no link check ran; and a request arriving after a failed check could probe the already closed link. Both are fixed.
- Three timing-sensitive tests are fixed at their cause (first-frame timeout in a test world, an export pipeline test that assumed a full queue).

## v0.24.1

### Fixed

- **A Worker that kept a dead Hub link after a standby now reconnects by itself, and the Android app no longer says "Connected" for it.** Seen on an Android TV: the Hub restarted while the TV slept without network; when the TV woke up the Worker kept its half-open connection and stayed offline on the Hub for hours while the app said "Connected", until Stop and Start. Causes: the keepalive measured the silence against a wall-clock time (a clock that is set back after a resume makes it look negative), the monotonic clock does not advance during a suspend (so a standby of hours counted as no silence at all), the Worker side waited 2 minutes of awake time before declaring a silent link dead, nothing told the Worker that the network had come back, and the status reported the last connected state with no sign of how recently the Hub was heard.
  - The Worker side of the link pings every 15 s and declares a silent link dead after 60 s (the Hub keeps 30 s / 2 min). The silence is measured on the monotonic clock. After a suspend (the wall clock moved on much more than the monotonic one) the link is verified at once with a ping that must be answered within 15 s. The dial (30 s), TLS and WebSocket upgrade, handshake (30 s) and control frame (10 s) stay bounded, and the backoff stays capped at 60 s with jitter.
  - New `minion worker reconnect [--reason TEXT]` (local op `worker_reconnect`): in backoff the Worker dials at once with a fresh backoff; while connected it checks the link with a ping and redials at once when the Hub does not answer (a working connection is kept). It never resumes a paused Worker.
  - `minion worker status --json`: `connection` now has `last_heard_at`, `last_heard_age_s` and `verified` (connected and the Hub heard within 45 s) for a connected Worker; the text status says when a connected link is not verified. An older Worker omits them.
  - Android app: a network callback (`ACCESS_NETWORK_STATE`) runs `worker reconnect` when a network becomes available or validated (at most once per 5 s). The status line shows "Reconnecting..." for a connected link that was not verified recently and "Waiting for the network..." without a network.
- **Android app: no "No Hub configured" flash after a boot.** A status read that failed or came before the Worker was up was taken as "no Hub": the app now also keeps its own record of the Hub it was set up with (removed by Forget), shows "Starting..." until the Worker answers, and no longer stops an autostart because the first status read came too early.
- **`--hub-worker` naming another Worker without a Hub no longer runs the op on the local Worker.** `session_create --hub-worker <id>` with no Hub configured created the session on the local Worker. Now every Worker operation with `--hub-worker` (or `MINION_HUB_WORKER`) that names a Worker other than the local one is refused with "--hub-worker names the Worker ..., but no Hub is configured, ..." unless the local Worker forwards it: `sessions_list` (as `worker_id`) and the session-control operations with a target (the Worker is put in the target, and the local Worker forwards it to its Hub or refuses it). Naming the local Worker itself runs the op locally as before; arguments that name their own Worker are kept. The same applies to `minion mcp`.
- **`minion mcp --hub-worker <id>` without a Hub judges a standing allow rule against that Worker.** A target without a `worker_id` is forwarded to the `--hub-worker`, but the allowlist matched it against the local Worker, so a rule for the local Worker's `main` let a write reach `main` on the other Worker. The gate now matches such a target against the `--hub-worker` (the Worker it ends up on); without `--hub-worker` it is still matched against the local Worker.
- **`--hub-worker` (`MINION_HUB_WORKER`) naming the local Worker works while the Worker is offline.** The local Worker was recognised only by the id of its current Hub connection, so in backoff an op it does not forward was refused as if another Worker was named. The id stored in the Worker's enrollment is now used while it is not connected.
- **Android app: no steady reconnect requests on a Wi-Fi signal change.** The network callback asked for a reconnect on every capability change of a validated network (Wi-Fi signal changes included), up to once per 5 s, and every request started the Worker's backoff over. Now only a transition asks (a network becomes available, or a network is validated for the first time since it came up or lost its validation), and on the Worker a reconnect request starts the backoff over at most once a minute (it still dials at once).

## v0.24.0

### Added

- **Kept sessions** (Worker part). A session can be marked as kept with the new Worker operation `session_keep_set` (`target`, `keep`: true or false; a write with `request_id`, needs `operate` on the session like `set_task`, audited locally, refused for people and API keys on a Worker that is not user-managed). The Worker remembers kept sessions in its own database (table `kept_sessions`, created outside the numbered migrations like `op_result_callers`, so a self-update rollback keeps it and an older binary ignores it) and saves the layout of each one every minute and within 15 seconds of a change: windows, pane splits (`#{window_layout}`), each pane's folder, and the agent tool in each pane (Claude Code or Codex) with its conversation id, found the way the workspace `wb-tmux-state` does (Claude Code's session registry by pid and process start, a `--resume` argument, the Codex rollout file the process has open). No screen content, keys or environment values are saved.
- When the Worker starts (after a reboot, a service restart, or on Android after the app service started its tmux again, also on boot when the app is Enabled), every kept session that does not exist is recreated detached with its windows, splits and folders (a folder that is gone falls back to the home folder), and each tool resumes its conversation: `claude --resume <id>` (or `claude --continue` when the id is unknown), `codex resume <id>` (or `codex resume --last`), then a login shell; other panes start the shell. An existing session with a kept name is never killed or changed. Restores are in the local audit (`session_restore`) and reach the Hub as ordinary `session_added` events.
- The keep flag follows a rename of the same terminal session (by its instance id). A kept session that ends while the Worker runs keeps its flag and is recreated only at the next Worker start; `keep=false` forgets it (also when the session is gone).
- `sessions_list` reports `"keep": true` on kept sessions; Workers that serve the operation announce the feature `session.keep.v1` (tmux hosts including the Android managed tmux; not psmux or ConPTY on Windows). Older Workers answer `unsupported_op`. Needs a Worker update.
- **Keep after restart** checkbox in the Hub web UI: on every session row of the Sessions page, the Control center and a Worker's page (a **Keep** column after State, sortable, the session code stays first), in a Worker's disclosed session list on the Workers page, and on the session page ("Keep after restart"). It is shown only for a Worker that announces `session.keep.v1`, is online, and to the owner or an admin; the tooltip says what it does ("Minion recreates this session with its folders and resumes its Claude/Codex conversation when the Worker starts again"). A change posts to `POST /s/<worker>/<session>/keep` (CSRF like the other forms), which calls `session_keep_set` as the signed-in user and shows the result or the refusal. A kept session the person cannot change shows "kept".
- The Hub serves `session_keep_set` on REST (`POST /api/v1/ops/session_keep_set`), and so on MCP and with `minion op`, routed like `set_task`: the owner and admins (operate), refused for another user and for a key without operate, audited like every write. A master session's direct grant reaches it on call streams at Control only (View and Message are refused), as does a session-control grant that gives operate.
- The Worker reports the keep flag on its state stream (`keep` on `events.snapshot`, `session_added` and `state_changed`; keeping or forgetting a session is a `state_changed`), so the Hub's session list (`GET /api/v1/sessions`, `keep`) and its live pages follow it within one poll. Older Hubs ignore the field.
- `minion` CLI: the `sessions_list` table has a **KEEP** column after CODE ("yes" for a kept session).
- **Android app self-update, Worker side.** On the Android app, `worker_update` no longer refuses: the Worker downloads the signed APK `minion-android-X.Y.Z.apk` of the exact release, from a full release `vX.Y.Z` (listed in its signed `checksums.txt`, protocol range from its signed `release-manifest.json`) or from an APK-only release `android-vX.Y.Z` (signed by `android-release.yml` for that tag; its protocol range is that of its base, the newest full release `vX.Y.*` at or below it, and without a base it is refused). The Sigstore verifier accepts the `android-release.yml` identity only for `android-v*` tags and `release.yml` only for `v*` tags. The APK is checked against the signed checksum while it downloads and staged in the app's private storage (`<state>/update/apk`, mode 0400, with the signed `checksums.txt` and its bundle). A downgrade or the same version (by version and by Android version code, also the code the app reports) is refused.
- The Worker hands the staged APK to the app only when no client is attached to a session and no agent is busy or waits for an answer in any pane (Minion's own session state), or at once with `"now": true` in `worker_update` ("Update now"). It stops new sessions, looks once more, then writes `<state>/update/apk-pending.json` (`id`, `tag`, `version`, `version_code`, `sha256`, `size`, `path`, `approved`, expiry two minutes later) for the app and follows the app's `<state>/update/apk-status.json` (`ready`, `block_reason`, `app_version_code`, and the `attempt` of that id: `installing`, `needs_confirmation_on_device`, `installed`, or a final `failed`, `refused`, `declined`, `interrupted`). A request the app does not take in time, or a failed install, is withdrawn, the staged files are removed and sessions are allowed again; a request of an earlier Worker run is withdrawn at start and its failure reported. New `worker_update_status` states `staged`, `waiting_idle`, `installing` and `needs_confirmation`, with a `detail` text (for example why the update waits). The app's readiness ("Install unknown apps" not allowed, updates off on the device, not reported yet) is the update block shown on the Hub and decides whether the Worker announces `self.update`; it is read on every hello. `remote_update=off` still vetoes. Needs the app update that reads the request.
- `minion worker apk-verify --tag <tag> [--json]` (hidden, for the app): authenticates the staged APK again offline (the Sigstore signature of the release workflow for that tag over the staged `checksums.txt`, and the APK's SHA-256) and prints tag, version code, SHA-256, size and path, so the app can require exactly those bytes in its install session.
- **Android app self-update, app side.** The app declares `REQUEST_INSTALL_PACKAGES` and `UPDATE_PACKAGES_WITHOUT_USER_ACTION` and installs the APK the Worker hands over in `<state>/update/apk-pending.json` with PackageInstaller. It authenticates the staged APK again with `worker apk-verify` (offline Sigstore check of the release for that tag), requires the package `cc.nasz.minion`, the version code of the request and above the installed one, and exactly one signer equal to the pinned release certificate (`android/signing-cert.sha256`, compiled in), then streams the file into the install session while hashing it against the authenticated SHA-256 (any difference abandons the session). On Android 12 and later the session asks for no user action (`USER_ACTION_NOT_REQUIRED`), so an update is silent once "Install unknown apps" is allowed for Minion. The commit result reaches a non-exported receiver through an explicit, mutable PendingIntent per session and is accepted only for that session id; a missing status counts as unknown. Right before the commit the app reads the request, the device setting and the switch again. At most one silent install per minute of uptime (Android's own throttle is 30 s); a commit result lost for 10 minutes ends the attempt.
- When Android still asks (Android 10 and 11, the throttle, a later targetSdk rule, **Ask on this screen**), the app shows a notification that opens Minion and an **Install update** button (D-pad) that starts the system confirmation; after the button the visible screen starts it at once, and the button recreates a confirmation lost when the app restarted. Installing from the button while terminal sessions run asks first ("N terminal sessions end; kept sessions come back").
- After an update, a `MY_PACKAGE_REPLACED` receiver starts the Worker service again when the Worker is Enabled or was running, so kept sessions come back as at every Worker start, and the app records the outcome.
- The app answers in `<state>/update/apk-status.json`: readiness (`ready` and `block_reason`: "Install unknown apps" not allowed, updates off on this device, not the release-signed app), `app_version_code`, and the `attempt` of the request it took (`installing`, `needs_confirmation_on_device` also while it waits for the owner, `installed`, or `failed`, `refused`, `declined`, `interrupted`, `unknown`, `blocked`, `off` with the reason), plus details for people (policy, Android level, last result). Outcomes also go to `<state>/update/apk-history.jsonl` (last 50).
- Minion screen: **Updates: Automatic / Ask on this screen / Off** (Off also sets the Worker's `remote_update=off` for its next start; the app refuses at once), the update status and whether "Install unknown apps" is allowed, and **Allow Minion to install updates**, which opens Android's "Install unknown apps" page for Minion (other settings pages as a fallback on TV builds without it). It is also asked once, as a one-time setup question, after the Hub is set up. A build that is not signed with the release key (a debug build) says it cannot update itself.
- **Android app updates on the Hub.** An Android Worker that can update itself gets **Update** and **Update now** on the Workers page instead of "install the new APK instead". The confirmation says how many sessions will restart and that kept sessions come back. **Update** waits until no client is attached and no agent is busy, and **Update now** installs at once (`"now": true`). Next to the version the page shows each step: downloading and verifying, verified, waiting for an idle moment (and why), installing, needs confirmation on the device, or failed with the reason. When the app cannot update itself, the page shows why, for example "Install unknown apps" not allowed.
- New op `worker_app_update_set` (administrators, audited with `app_update=<policy>`): how the Hub updates one Worker, set on the Worker page under **App updates**. **Automatic** makes the Hub send its own release by itself to an online, older Android Worker that announces `self.update`, with the rights of the administrator who chose it. Each start, install and failure is audited as `worker_update` with `auto=true`, and a failed release is not sent again. **Manual** is the default (the Update button). **Off** makes the Hub refuse `worker_update` for that Worker. `workers_list` reports `app_update` (`auto` or `off`). Hub schema 42 (`worker_app_update`). The device's own Updates setting still wins.
- Guide [Android app updates](docs/guides/android-updates.md): the one-time step (install this version by hand and allow "Install unknown apps" for Minion), what happens during an update, who controls it, how to turn it off, and the limits.
- **Android device control (on-device adb), present but off.** A Worker in the Android app can run `minion adb status`, `shell` (remote exit code, timeout 120 s by default, at most 3600 s), `screencap` and `input` (validated `keyevent`, `text`, `tap`, `swipe`) on its own device with Android's shell rights (uid 2000), over Wireless debugging on `127.0.0.1` only: no PC, no root, no adb server, no `tcpip:`, no TCP listener. The adb client runs in the app (own Kotlin client on platform TLS 1.3, adb key in Android Keystore, SPAKE2 pairing through an Apache-2.0 JNI shim over BoringSSL 0.20261020.0, pairing code typed with the D-pad in an overlay keypad and never passed to the Worker); every new connection must prove it is the device's adbd (a uid 2000 callback) before anything is sent. Only on a dedicated, unshared Worker; enabled only on the device, disabled from the app, the Hub Worker page (**Device control** panel with **Disable**, op `adb_disable`) or any share change. Every operation is audited (`state/adb/audit.log`, Worker log, Hub panel) without commands or output. Needs Wi-Fi: Android turns Wireless debugging off without it. **Off in every build until the device gate passes:** without `-PminionDeviceControl=true` the app has no Device control entry, no extra permission and no native library, and the `adb_*` ops are Unreleased in the catalog and answer "not available in this build". Guide: docs/guides/android-device-control.md.
- Android app: panes get `MINION_BINARY` (the path of the packaged `minion`, refreshed on every start) and an `ENV` rc file that defines the `minion` alias and then runs the owner's `~/.mkshrc`. This applies to every build.
- Android build: `MINION_DEVICE_CONTROL=true` makes `scripts/android/build-apk.sh` and `sign-apk.sh` build and verify a device control gate RC; `verify-apk.sh` now also checks that a normal APK has no device control parts (`--device-control` for the gate RC).
- Android device control: **legacy adb on 127.0.0.1:5555 first**, then Wireless debugging. Where the firmware already runs adbd on TCP 5555 (as on some projectors and TV boxes), the app connects there on loopback without Wi-Fi and without pairing: it signs adbd's AUTH token with its adb key (RSA PKCS#1 v1.5 over the SHA-1 DigestInfo, as AOSP adb), and on the first connection offers its public key so the TV shows "Allow debugging?" once (tick "Always allow"); later connections are silent. The same provenance check (uid 2000) runs on both transports, only 127.0.0.1 is dialled, and Minion never opens or changes port 5555. New state `AWAITING_AUTHORIZATION` and error `needs_authorization` ("confirm 'Allow debugging?' on the TV"); `minion adb status`, `adb_status` (`transport`: `legacy-loopback` or `tls-loopback`), the Hub panel, the app screen and the notification show the transport in use, and audit entries carry it. Still off by default and only in `-PminionDeviceControl=true` builds.

- **File transfer** (files.v1): pull and push of files and folders between the folder of a session on a Worker and a caller (another Worker's session, the CLI's current folder, the browser), relayed by the Hub, which keeps no content. `minion files ls|pull|push`, the MCP tools `file_list`, `file_pull` and `file_push` (local daemon), the Files panel and the File transfers history in the web UI. Confinement to the pane's folder (no `..`, absolute paths, symbolic links or other mounts), push-protected and pull-sensitive names, stage-verify-publish with SHA-256 per file and a manifest digest, no-replace publish unless `--overwrite`, resume of stable single files with `Range`/`If-Range`, limits (4 GiB, 100,000 entries, 2 transfers per Worker). Authorization of both ends at admission, every 15 s and at a commit gate before the receiver may publish; API keys need the named actions `file_read`/`file_write`, grants and acceptances the flags `files_pull`/`files_push` on a Verified source. The Worker's local switch `file_transfer` (`on`, `send_only`, `receive_only`, `off`) cannot be lifted by the Hub; the Hub policy `file_transfer_policy` applies on top. Linux, macOS and Android Workers; Windows Workers answer `files_root_unknown`. Needs Hub and Worker update (Hub schema 43, `file_transfer`); an older Worker gets `unsupported_op`. Guide: docs/guides/file-transfer.md.
- A session on one Worker transfers files with a session on another Worker only from a Verified source: its daemon sends `file_list`, `file_pull` and `file_push` on the master lane of the session's bound lease (a bound master, or a grant bound to the prepared terminal) when the command runs in that pane, and the Hub decides them on the `files_pull`/`files_push` flags, again while bytes move. The same requests on an ordinary call stream (a Claimed source) are refused with `forbidden` and a message that says how to bind the session and set the flags. The Hub serves the caller legs a Worker opens on its connection and `file_receipt` on the Worker's call stream.
- The welcome of a v0.24.0 Hub carries `files_v1` when the Worker announced files.v1; only then do both ends enable data legs (stream kind `fx`) on that connection. An older Hub omits it and an older Worker never sees an `fx` stream.

### Changed

- **Android app: starts by itself unless Disabled** (A122, A124). Once a Hub is set up the Worker is Enabled by default and starts after a device restart (`BOOT_COMPLETED`), after an app install or update (`MY_PACKAGE_REPLACED`, also when it was stopped) and when the app is opened. One line under the status says what happens: "Running · starts automatically", "Stopped · starts automatically after restart", "Running · disabled: will not start after restart" or "Stopped · disabled". Separate D-pad buttons: **Stop Worker now** (stops it; it stays Enabled, so it starts again after the next restart or update, and opening the app does not start it before that), **Disable: do not start after a restart** (a running Worker keeps running; an app update only interrupts it), and **Enable: start after every restart** (also starts a stopped Worker at once). Installs whose owner answered **No** to the start-on-boot question or cleared its checkbox stay Disabled; all others become Enabled. The one-time question "Start Minion when this device turns on?" after the first pairing and the checkbox are gone in favour of these buttons. An automatic start after a restart or update whose first read of the Worker status fails (a device still busy right after boot) tries again three times, 5 seconds apart, before it gives up. App only: no Hub or Worker change.

## v0.23.0

### Added

- Invitation keys can name the Worker they enroll (`worker_name` in `invitation_create`, shown by `invitation_list`; Hub migration 0037). The Hub stores that name for the new Worker whatever name the Worker announces, so a Worker set up with the key or join token alone (the Android app, or any older Worker) gets the name chosen on the Hub, with the usual owner prefix (a reusable key names the next Workers `-2`, `-3` and so on). The Worker learns the name from the Hub's welcome and `minion worker status` shows it. The name of "Add a Worker in one step" on the Add worker page now sets both the key's label and the Worker's name; the Invitations page has a separate optional "Worker name" field and shows it in the list. Unused one-time keys made before the upgrade keep their name as the Worker name when it is a valid Worker name (no spaces or colons). A key without a Worker name leaves the Worker its own name, as before.
- Worker page: a **Name** panel renames the Worker (`worker_rename`), for its owner and for administrators (any Worker). The name keeps the owner prefix and must be unique among the owner's Workers; the rename is audited (`worker.rename`) and a connected Worker reconnects to learn the new name. Session links, grants, keys, trust, sharing and pipes name the Worker by its id and keep working.
- Short session codes that are easy to read aloud: every session gets a code `<worker number>-<session number>`, for example `5-667`. The Hub gives every Worker a number (sequential, never given again, also after the Worker is removed; existing Workers are numbered in enrollment order by migration 0039) and every session of a Worker a number the first time it lists the session (never given again within that Worker). On a Worker that reports tmux instance ids the number follows a rename and a session created again under the same name gets a new one; without instance ids (psmux, older Workers) the name is the identity, so a session created again under the same name keeps its number. Mappings not seen for 30 days are pruned; their numbers are not reused.
- The code is shown first: `code` in `sessions_list` results routed by the Hub and in `GET /api/v1/sessions`, `number` in `workers_list`, a CODE column first in `minion sessions_list`, and a monospace badge before the session and Worker names in the Hub web UI (session lists, Workers page, grant pickers).
- A session code is a target through the Hub: `--target 5-667` (also `#5-667`, `s5-667`, `5-667:0.1`), a string target `"5-667"` in REST, or `{"session_name":"5-667"}` without a `worker_id` (MCP, CLI). The Hub resolves it to the Worker and the current session name and then decides as for the name; an unknown code and a session the caller cannot see give the same `target_not_found`. Old Workers need nothing. Without a Hub (the local control socket) `5-667` stays an ordinary session name: codes are Hub-only.
- Android app: optional **Hub address override** in **Pair with a Hub** and **Use a join token** for networks whose DNS cannot resolve the Hub (for example `minion.example` at `192.0.2.10`). Only the dial address changes; TLS SNI, the certificate name check and the HTTP Host stay the hostname. Saved in the app and passed to the Worker on every start (`MINION_HUB_DIAL_ADDRESS`), shown on the status screen, cleared with **Clear Hub address override** or **Forget this Hub**. Android only: other builds ignore the variable.
- The full session page has a breadcrumb in the top bar: Control center / Workers / Worker / session, every part a link. The Worker and the session part open a quick switcher (filter as you type, arrow keys, Enter, Escape) with the Worker's sessions and your other Workers, from the same live lists the Workers and sessions pages show. A session code, when the Hub reports one, is shown before the name.
- `minion claude allow | status | revoke`: an owner-approved, standing permission for Claude Code to use the Minion MCP tools on chosen Workers and sessions without a prompt per call. `allow` shows exactly what it adds, asks on the terminal (`--yes` for scripts), refuses to run inside Claude Code, and writes only the user settings (`~/.claude/settings.json`, with a backup) and the Minion allowlist (`minion/claude-allow.json` in the user configuration directory: `~/.config` on Linux, `~/Library/Application Support` on macOS, `%AppData%` on Windows; `minion claude status` prints it). Concurrent `allow` and `revoke` runs, also of different Claude Code profiles, take one lock next to the allowlist. Guide: docs/guides/claude-code-standing-allow.md.
- `minion mcp` enforces the allowlist: while it exists, a write to a target outside every rule is refused before it is sent ("not in a standing Minion allow rule; ask the owner or use the CLI"); the file is read on every write call, so a revoke applies at once. An allowlist with write ops exposes the write tools without `--allow-writes`. Without an allowlist nothing changes. A read tool that a rule names (`session_snapshot`, `session_capture`, `pipe_read`) is limited to the rule's targets in the same way; `sessions_list` and `workers_list` are not. A target is judged as it runs: with a Hub, a target without a `worker_id` is the `--hub-worker`; on the local control socket it is a session of the local Worker (matched by the id the local Worker reports, whatever `--hub-worker` says); a session code without a `worker_id` is refused under a rule ("use worker_id and session_name"). Write tools that exist only for the rules refuse every write once the last rule is revoked, until `minion mcp` restarts.
- Audit: a write sent under a standing rule carries the rule id (`client_rule` in the local and call frames, the `Minion-Client-Rule` header on REST); the Hub records it in the audit detail as `client_rule=<id>`. It is an unverified label and never an authorization input; older Workers and Hubs ignore it.
- **Command shells** (A116). The owner of both Workers of a Control grant that names one target session (or an administrator) can mark that session as a command shell of the source session: **Access > Grants > Mark as command shell**, or `grant_set` with `"command_shell": true` (absent keeps the flag, a level below Control clears it). A `send_text` or `send_keys` of that source into that session is then a normal write: the Hub adds `shell_ok` and the grant id to the request origin, and the Worker skips the `shell_pane` guard, and only that guard, without `force`. Other callers, other sessions and local callers still need `force`. The Hub decides it on every call, so unmarking or revoking applies to the next call. The audit event of such a write has the detail `command_shell=<grant id>`; `grant_list` and `access_matrix` show the flag. Nothing is told to the target session. An older Worker ignores the flag and refuses with `shell_pane` as before. Needs Hub and Worker update (migration 0040, column `session_grant.command_shell`).

### Changed

- **Hidden sessions per Worker.** Whether new hidden sessions (Windows ConPTY inside the Worker, a tmux server that is not the person's default one, the Android app) may be created is now a choice of each Worker: Allow, Refuse, or each person's account setting (the default, so nothing changes on upgrade). The owner sets it on their own Workers, an administrator on any Worker, main and infrastructure Workers of other users included, from the Worker's page (panel **Hidden sessions**) or with the new operation `worker_hidden_sessions_set` (`hidden_sessions`: `allow`, `refuse` or `default`; audited with `hidden_sessions=<choice>`). `workers_list` reports the Worker's own choice as `allow_hidden_sessions` (absent without one). The account-wide **Account > Sessions** setting and `account_prefs_set` stay and are the default for Workers without their own choice. The Hub setting `hidden_sessions` (`allowed`, `disabled`) still decides for everybody. Hub-only: no Worker update is needed (migration 0038, table `worker_hidden_sessions`; the choice is dropped when the Worker is reassigned to another owner).
- Android app: after the first pairing or join, the app asks once **Start Minion when this device turns on?** with explicit **Yes, start automatically** (focused by default for a TV remote) and **No** buttons that say what each choice does, then shows "Minion keeps running in the background" and moves itself to the background. The status screen has **OK, keep running in the background**; Back and Escape do the same while the Worker runs and never stop it (stopping stays **Stop Worker**). The start-on-boot option now reads **Start Minion automatically when this device turns on**. App only: no Hub or Worker change.

### Fixed

- A lost session loses its permissions also when a new session takes its name quickly. The Worker reports each session's instance id on its event stream (`instance_id` in `events.snapshot` and `session_added`/`state_changed`), and a session killed and created again under its name between two polls (also by a tmux server restart) is now reported as removed and added, so the Hub purges its name-only master nomination and its grants. The Hub stores the last instance of every session name (migration `0041_session_instance.sql`): a name listed again with another instance after a disconnect, or in the first snapshot after a Hub restart, is a new terminal (first seen now, old grants purged) instead of keeping the old first-seen time or the 0 that passed every grant. Workers and hosts without instance ids (older Workers, macOS, psmux, ConPTY) keep the name-only rule; an older Hub ignores the new member.
- The Hub checks a name-only (Claimed) master nomination at call time like a direct grant: a source session that is not listed or was first seen after the nomination has no grant, also before the purge has deleted it; a session target of a session-limited acceptance first seen after the acceptance (or not listed) is left out.
- A session-bound master whose incarnation is no longer reported shows `retired` also when the Worker reports no candidates at all (it showed `waiting`).
- Docs: the architecture record no longer says that a session recreated under the same name inherits a grant.

## v0.22.0

### Added

- The Hub tells the target Worker which session made a brokered call: the request origin carries `source_session`, `source_proof` (claimed or verified) and, when one grant allowed it, `grant_id`. The target Worker keeps them in its local audit. They attribute and never authorize: no Worker decision reads them.
- Workers on Linux tmux hosts whose kernel boot id is readable report a stable instance id for each tmux session (`instance_id` in `sessions_list`; feature `session.instance_id.list.v1` announced in the hello). A session created again under an old name gets a new id; a renamed session keeps it. It is metadata only: targets are still resolved by name. macOS, psmux and ConPTY Workers report no instance id. The Hub does not use it yet.

### Fixed

- A local caller on another tmux server of the same user is no longer taken for the Worker's session that has the same pane id: the client sends its tmux server socket with the pane, and the Worker names no source session unless both socket paths resolve to the same socket file. A client that cannot tell its tmux server (`$TMUX` missing or malformed) says so, and gets no source session either (psmux keeps the mapping it had). An older client is handled as before.
- The Worker refuses a session operation from the Hub whose target names another Worker, and a repeated `request_id` from another caller or with another payload answers a conflict instead of the cached result of the first request.

## v0.21.0

### Added

- **Session grants.** One session may reach a session on another Worker (or every shared session of that Worker, future ones included) at a level: **View** (`workers_list`, `sessions_list`, `session_snapshot`, `session_capture`), **Message** (also `send_text` as a submitted prompt to an AI agent pane: the Hub makes the send agent-only, requires `submit`, refuses `force`, and answers `unsupported_op` when the target Worker does not announce the agent-only send) or **Control** (also `send_text` to any pane, `send_keys`, `set_task`, `answer`). The owner of both Workers decides between their own Workers, an administrator between users. Creating, changing and approving a grant need a signed-in browser session: an API key, a Worker, a session and an act-as session are refused. A grant between two sessions of one Worker is refused. Master sessions and "accepts control from" work as before, and with no grants the Hub decides as v0.20.6 did. Hub-only: no Worker update is needed (migration 0032, table `session_grant`).
- Operations `grant_list` (an owner sees the grants that touch their Workers, an administrator all), `grant_set` (create, or change level, expiry and note with `id` and `if_revision`), `grant_revoke` (the owner of a Worker it touches, an administrator, an API key with `operate` on one of the Workers) and `grant_approve` (administrator). A change made for an outdated revision answers `conflict`.
- A grant ends by itself: grants that name a session are deleted when the session ends, is renamed or stops being shared; every grant of a Worker is deleted when the Worker is removed or changes owner. A grant that an administrator decided is **suspended** when that administrator loses the role or is deactivated, stays suspended when the role comes back, and works again only after an administrator approves it. An expired grant stops working at once and is deleted 30 days later. The Hub reads the grants on every call; a running call is checked again within 30 seconds and ends when its grant was revoked, changed, suspended or has expired.
- **Access** (`/access`, every signed-in user): the matrix "Who reaches what" shows which session reaches which session on another Worker right now, through a master session or a grant, the level in effect, the layer that blocks a pair (suspended, expired, authority, owner rule, Worker pending, not shared, Worker offline), and whether the source is Claimed (a name its Worker reports) or Verified. It has Refresh, an "As of" time, a filter, a print layout and a list form on narrow screens, and changes nothing. A user who is not an administrator sees the pairs with one of their Workers at either end; a session of another owner appears as "a session of <owner>". The same as the operation `access_matrix`.
- **Access > Grants** (`/access/grants`): the list of grants with source, target, level, state, who decided and until when; add a grant (source, target or every shared session, level, no end / 7 days / 30 days, note), change its level, revoke it, and approve a suspended one (administrators).
- **Access > Why?** (`/access/why`) and the operation `access_explain`: for one source and one target, every check in order (caller, grant, authority, time, sharing, Workers, preview-only) as pass, fail, not evaluated or unknown. Matrix cells link to it.
- Audit: grant changes are recorded as `grant.create`, `grant.update`, `grant.approve` and `grant_revoke` with the target, the source session, the grant id and a k=v detail, refusals included.
- Guide [Access: who reaches what](docs/guides/access.md).

### Changed

- Audit: events carry a source session, a grant id and a k=v detail (migration 0033). Minion control changes record what was set, brokered writes name the calling session, and a refused brokered write is recorded as `denied` instead of `failed`.
- A session that holds direct grants gets a `sessions_list` answer cut to the sessions it may read.
- Calls that a session makes through a grant or as a name-only master are decided once more just before the request is written to the target Worker ("the grant was removed or changed"), and a running call ends after two failed re-checks in a row instead of continuing.
- Access > Minion control uses the whole window, shows every Worker row without an inner scroll box, names the owner in the matrix, and has a Refresh button, an "As of" time and a print layout.
- The guides [Minion control](docs/guides/minion-control.md) and [Session control](docs/guides/session-control.md) point to the new guide; statements that no longer hold (creating a 0.8.0 grant in the web UI, "Add a master session") are corrected.

## v0.20.7

### Fixed

- Minion control: a name-only revoke (`control_set_master` with `master=false`, `session_control_set` without targets) of a session that holds an active session-bound master is refused with a conflict instead of answering delivered and revoking nothing; the check runs in the same transaction as the delete.
- Access > Minion control: an acceptance limited to some sessions shows "limited (n)" and an acceptance that allows nothing shows "blocked" (also on a Worker that accepts all Workers); a tick on a limited row keeps its list instead of widening it to every session; a failed "Who can control this session?" check says so instead of showing "no master session".
- Minion control: withdrawing "accepts control from" for one Worker on a Worker that accepts control from all Workers no longer widens that source to every shared session (the Hub keeps a row that allows nothing); `control_set_master` and `session_control_set` refuse to revoke a session-bound master by name instead of answering delivered and revoking nothing; `control_check` reports a store error instead of leaving the master out.
- Access > Minion control no longer shows a plain tick for an acceptance that is limited to some sessions (badge "limited (n)") or that allows nothing (not ticked, badge "blocked"); ticking a limited acceptance no longer replaces its limit.

## v0.20.6

### Fixed

- Linux Worker started at shell login (installs without systemd): interactive shells no longer print `[1]`, `[2]` and `Done ( IFS= read -r minion_bin && exec "$minion_bin" worker start --at-login ... )` job lines. The login block now starts the Worker in the background of a subshell, which creates no job in bash, zsh or dash. A guard holding the shell's PID makes the block run once per shell when `~/.profile` sources `~/.bashrc`, while every other shell (a child shell, a tmux pane, also with `set -a`) still checks the Worker. New installs get the new block. Existing installs: the Worker never changes a startup file (not `worker run`, `worker start` or a self-update). When a startup file still holds the block of v0.20.5 or earlier, the Worker logs it once at start and the Hub's Worker page shows "Login startup is outdated — run `minion worker up` on this host to remove the 'Done' messages in new shells". `minion worker up` replaces that exact block (byte for byte between its complete marker lines) in `~/.profile`, `~/.bashrc`, `~/.bash_profile`, `~/.bash_login` and `~/.zprofile`: it writes the new version to a new file with the same group and mode, syncs it and renames it over the original, and keeps the displaced version as `<file>.minion-backup` (`.minion-backup.1` and so on; mode 0600). It leaves a file as it is and prints a one-line repair (delete the old block between the marker lines, run `minion worker up` again) when the file is a symbolic link, has extended attributes or an ACL, has other hard links, belongs to another user, is in a directory with a default ACL, or changed (owner, group, mode, size, modification time or content) while it was updated. Such a file never stops `minion worker up`, and it no longer adds a second block.

### Changed

- `send_text` to an agent that is busy with a turn is no longer refused (without `force`). The text is typed into the input line and the submit key is **never** pressed automatically, for every agent, Claude Code included: a permission dialog can open between the Worker's last look at the screen and the key, and an Enter would answer it (for example approve a Bash command); no screen check can close that gap. With `submit` the outcome is `partial`, reason `busy`, warning `session_busy`, and the note "session busy: the text was typed into the input line but not submitted, so it cannot answer a permission prompt by accident; when the session is ready, check the input line there and press Enter (do not send it again — it would be typed twice)". Without `submit` it is `delivered` with the busy note. A multi-line text is typed into a busy pane only for Claude Code and Codex, which enable bracketed paste (tmux and ConPTY bracket a paste only for a program that enabled it); into any other busy program nothing is typed, because a line-oriented program could submit the first line: `failed_not_sent`, reason `busy`, forceable, note "session busy: multi-line text was not typed, because this program could submit it line by line; send it when the session is idle (or with force=true and a new request_id)". The Hub's session page shows "Typed, not submitted — the session is busy; press Enter in the session." and keeps the draft in the box and as the recoverable copy, as for any partly sent text. `force=true` behaves as in v0.20.5. `send_keys` to a busy agent is still refused as `busy` (forceable). The Worker audit records such a send as `partial` (or `delivered`) with reason `busy`; a delivered one is not a failure.
- Every refusal of a write carries a `note`: what stopped it, why, and how to send anyway (for example force=true with a new request id). The CLI prints it (`note:`), MCP results include it (derived for a Worker older than this release), and the Hub's session page shows it under the result; text sent into a busy agent is shown there as an information notice, not as a failure.

## v0.20.5

### Changed

- Hub settings `listen` (`MINION_LISTEN`) and `management_listen` (`MINION_MANAGEMENT_LISTEN`) take a plain port number: `8443` means every interface (the default is now shown as `8443` instead of `:8443`), and a plain `management_listen` port such as `8444` means `127.0.0.1:8444`. A plain port is digits only. The forms `:8443` and `host:port` keep working exactly as before, including the values v0.20.4 accepted such as `127.0.0.1:+9443` or a long zero-padded port: an upgraded Hub never refuses to start on a value v0.20.4 started with. The TrueNAS updater and the self-update readiness probe read the port the Hub binds from every form.
- Browser sessions: `session_ttl` (`MINION_SESSION_TTL`, **Administration > Hub settings**) is now the **idle** lifetime, default **2 hours** (was a fixed 24 hours from the sign-in). A request the person makes on the Hub's own pages extends the session: the browser must show that (Fetch Metadata `Sec-Fetch-Site: same-origin`, or `none` with `Sec-Fetch-User: ?1`; without Fetch Metadata an `Origin` or `Referer` equal to the Hub's public origin). Timed polls, refreshes after live events, live streams and their re-checks, the routes pages poll (also from tabs opened before the upgrade), requests from other sites and requests without such evidence do not. A local password session ends 12 hours after the sign-in whatever the activity; an OIDC session 7 days after it; these caps do not depend on `session_ttl`, and a `session_ttl` above 12 hours acts as 12 hours (also for the first idle end of a new session). A lowered `session_ttl` applies to open sessions on their next request; sessions of v0.20.4 are clamped the same way on first use. The session cookie now lives until that absolute end (the Hub decides validity).
- When the idle lifetime of an OIDC session has run out, the person's next page load on the Hub (a refresh, a link, the address bar; never htmx, a fetch, a poll or a stream, and never a page load another site caused) goes through the identity provider with `prompt=none`: while the identity provider's own browser session is valid it answers without any interaction, the Hub signs in through the ordinary sign-in path (a new session and cookie, the role rules applied, audited as `login`) and returns to the same page. When the identity provider answers `login_required`, `interaction_required`, `consent_required` or any other error, the Hub's sign-in page is shown and returns to the same page after the sign-in. Nothing extends or renews an expired session: ending the person's browser session at the identity provider prevents a later silent sign-in (a Hub cookie in foreground use keeps working up to its absolute end; deactivate the user in the Hub to end access at once). Every other request of an expired session gets a quiet `401` with `X-Minion-Session: idle` (`reason: session_idle`); pages show "Session paused" with a Continue button that reloads the page (every other control, Sign out included, keeps working as it is). The inspector and the terminal view keep their frames, drafts and screen (hidden) on any missing sign-in, expired or absent cookie alike, and destroy nothing without the person; a paused terminal sends again only after a fresh read whose server-issued principal context matches the view. A terminal no longer reloads itself on Worker events while nobody uses it (a page load would extend the session): it shows "Out of date" and reloads on the next click. The sign-in buttons of the login page keep the return path. See [browser sessions](docs/security.md#browser-sessions).

## v0.20.4

### Added

- Sessions and Worker pages: a **Name** column shows the name you gave a Claude Code conversation with `/rename` (sortable, searchable). The Worker's Claude exporter shows the status line's session name only on evidence that you typed it: the transcript holds the record of your own `/rename <name>` command (only those records are decoded, searched incrementally in bounded steps, nothing else of the transcript is kept). An AI-generated title, the title an unnamed `/branch` derives from the first prompt, a title set by a prompt hook and a name given with `claude --name` are not shown. A new name is shown only once confirmed; until then (also while the transcript cannot be read) the session shows no name, and an older status-line callback that finishes late never brings back a name; a conversation that ended (`/clear`) never shows its name. The name travels only on the Worker's session state stream to its Hub, for the Hub's pages: `sessions_list`, `session_snapshot`, `session_capture` and the CLI do not report it. On the Hub a name is shown only when the read of the session was authorized under the owner whose Worker connection reported it (one ownership snapshot, also for the event stream, whose name-bearing events are authorized afresh): after a reassignment neither owner sees the other's names. Codex thread names are not shown: Codex stores automatic titles in the same place. A long name wraps (14 to 28 characters wide). The Sessions table switches to the card layout by the width of its own box instead of the window (cards below 1240 px, or 1320 px with the Owner column), so the rail, the inspector or the Name and Owner columns never make it scroll sideways; in the card layout an empty Name is left out and the hidden column header with its sort buttons is out of the Tab order (a phone keeps its sort bar). Needs an updated Worker; older Workers show an empty Name.

## v0.20.3

### Fixed

- Sessions and Worker pages: the session table shows the state details in their own columns instead of stacking them in the State cell: **State** (the badge), **Activity** (for example `2 shells` or `1 shell, 1 subagent`), **Source** (`Claude Code hooks`, `Codex hooks`, `Terminal screen`) and **Last event** (time and how long ago). The new columns sort (Last event to the millisecond). From 1280 px each session is one line; below that, where the table would not fit beside the menu, each session stacks as a card with labelled fields and leaves out empty details (an empty-list message stays visible).

## v0.20.2

### Fixed

- Hub logs: every audit event (sign-ins and failures, settings, invitations, API keys, Worker approval, role changes, session control) is also a structured log record at INFO, or WARN for a denial or failure, with actor, target, outcome and request id; the syslog and OpenTelemetry sinks at level info now carry them. Responses carry `X-Request-Id`.
- Audit: one row per change (the dispatcher no longer adds a second row for an operation that audits itself), and the audit page shows user and Worker names next to the ids.
- A write that someone makes on a Hub-connected Worker's own session through the local socket (for example `minion send_text`) is reported to the Hub audit as `local.<op>` (actor `worker:<id>/local`, only a resolved session, known outcomes and reason codes, a per-Worker budget; a cached duplicate is not reported again; a v0.20.1 Hub gets no report), and the session's Details show harness, model and usage when known.
- Diagnostics shows the log sinks' last success, last error and drop reasons, and says which `MINION_TRUSTED_PROXIES` value fixes a wrong client IP behind a proxy. `MINION_LOG_HOSTNAME` sets the host name of exported logs.
- Usage: an estimated cost of zero without any token count shows Unknown, a duration says whether the harness reported it or the Hub observed it, and a missing Codex model says why.
- Usage: a Claude subscription account no longer flips between an idle session's old reading and an active session's current one (for example weekly 4% without a 5-hour window, then 20% with 5-hour 3%). Idle sessions re-send their last limits every few seconds; such a re-send keeps the time the limits were first seen, and the Worker, the Hub and the read-back merge each window across sessions and Workers (the later reset wins, then the higher used share). The card says **No 5-hour window reported** only when recent active reports lack it (it does not claim a plan property: a capped plan reports the window again once one is open); otherwise the 5-hour limit shows as unknown.
- Usage: API-key and custom-endpoint account totals are split into **Running now** and **History · last 90 days** (which includes ended sessions), so history is not read as current spend. A Claude run that ends inside an open tmux session (`SessionEnd`) is shown as stopped, and a re-sent report never reopens an ended session unless it has the same start time.
- Usage: a passive collector with recent limits shows **Passive · from Claude status line** and the time of the last sample instead of **Waiting for native observations**.
- Master CLI: `workers_list` reports `not_listed`, and the help of Hub-only operations and `sessions_list` says how to reach another Worker.
- Shared sessions report native Claude Code activity, including background shells and subagents, and Codex turn activity. The Worker and Sessions pages show the observation source and last native event time.

## v0.20.1

### Fixed

- Claude Code usage: the Worker now reads the whole status line — tokens, cost and the account's limit windows. A plan without a 5-hour limit shows only the windows it has.
- Sessions on an API key, an API key helper or a custom endpoint, set in the environment or in the profile's settings, are shown as **Custom endpoint** or **API key**. Their limits stay with that access; they are never attributed to a subscription login. The subscription account is bound automatically, also for Workers set up by v0.20.0.
- A Worker update that cannot run, for example because the release is not published yet, shows the reason on the Workers page. The audit records it as failed. **Update** is disabled while the Hub's release is not published.
- The Claude exporter state is current on every report, and a manual scan or Refresh bypasses the Worker's cached harness scan.

### Added

- **Last checked** and a **Refresh** button on the Usage views, the account cards, the Harnesses page, the Worker page and Updates. A refresh asks the Worker for fresh data, at most once every 10 seconds per Worker.

## v0.20.0

### Added

- Harnesses page (Workspace → Harnesses): tick the coding harnesses you want (Claude Code, Codex, Gemini CLI, Qwen Code, OpenCode, Aider, Cline), check all your Workers with one click and see which have each one installed or missing.
- Claude Code usage without manual steps: once usage monitoring is accepted, the Worker adds its status-line exporter to each Claude Code profile (the existing status line keeps working; managed settings are left alone), so session tokens, cost, model and the 5-hour and weekly limits are reported. Turn it off with `usage_claude_exporter=off`; `minion worker config usage integrate claude --remove` restores the previous status line.
- Sessions on an API key or a custom endpoint are recognised: each session shows its access (subscription, API credential, or custom endpoint with its host; key values are never read), and API and endpoint accounts show token and cost totals.

### Changed

- The Windows join command carries the join token like the Unix commands, and the join token is shown above the commands on Add worker.
- Account e-mail addresses are shown in full to the Worker owner and Hub administrators.
- Limits have readable names ("Weekly limit", "5-hour limit") instead of internal identifiers.
- Session lists use natural order (wb-2 before wb-10).
- Usage → Workers shows the Claude exporter state per Worker with the exact fix; stale accounts say why.
- The Updates page explains how to set up automatic Hub updates when no host updater reports.

### Fixed

- Usage detects Claude Code and Codex started through a wrapper shell, idle Claude Code 2.1.330 sessions show Idle, and Claude Code sessions on Windows are classified.
- `install.sh --service` and `--root` on a host without systemd (for example a container) stop before changing anything and point to "Run as me".

## v0.19.0

### Added

- Presence records: a running Worker publishes a small record (`minion.presence/1`) that other programs can read to see whether it runs for a user or as root, and its version. User Workers write privately (0600); a root Worker writes world-readable files in `/run/minion-presence` (`/var/run/minion-presence` on macOS). See [Read the Worker's status from another program](docs/guides/integrate-local.md).
- Nominated usage read-back: users nominate a session and a provider token bucket, administrators a Hub-wide pair; the Hub copies the published meters (percent, amounts, `ms` durations, headline, expiry, coverage) to Workers, where programs can draw a progress bar. New statistics appear as new meters. See [Usage and subscription limits](docs/guides/usage.md#show-usage-on-your-workers-nominations) and [security](docs/security.md#the-public-presence-files-of-a-root-worker).
- A discovery command that reads and verifies the presence records of the account and of root (`minion worker discover [--json] [--usage] [--state-dir DIR]`, JSON schema `minion.worker-discovery/1`, exit codes 0 running, 1 none running, 2 search failed). `minion worker status --json` gains an optional `usage` field. The Hub delivers nominated usage to Workers over a Hub-only control frame (`readback.apply`), acknowledged after local publication, retried with backoff and reconciled every 60 seconds, with a 5 minute lease; it is cleared when a Worker is revoked, reset, replaced or changes owner.

## v0.18.0

Released 2026-11-21.

### Added

- Prepared Claude Code sessions can receive generation-bound Minion Master tools only while nominated. The first qualified attachment is Claude Code 2.1.330 on Linux tmux with the required kernel peer-lifetime capability. Revocation withdraws the current catalog and denies stale calls at the Hub; historical native declarations can remain. Unprepared running sessions and unqualified harness/platform combinations report their limitation instead of changing shared profiles or restarting coding sessions. See [AI agents](docs/guides/agents.md).
- The Hub's Usage menu shows authorized session statistics, native account limits, per-account collectors, historical snapshots and private token buckets. CLI and Hub-connected MCP clients can read the same scoped data. See [Usage and subscription limits](docs/guides/usage.md).
- Metadata-capable Workers disclose collection, including unshared session metadata, at enrollment. The independent console sharing and control rules still apply. Existing enrolled Workers can review the policy before enabling the new reports.

### Fixed

- Syslog reconnects honor backoff after every failed write, including a failed retry.

## v0.17.0

Released 2026-11-21.

### Added

- **Android Worker app:** a signed sideloadable APK includes both armeabi-v7a and arm64-v8a native Workers, supervised private tmux, foreground-service status, structured pairing, TV launcher and D-pad support. The release certificate is stable across updates; the APK is covered by the signed release checksums. Device-specific ARM/TV/root validation remains required; root must be granted externally.

- **Hub updater for TrueNAS (host executor).** `minion hub-updater` (Linux) runs as root on the NAS from a TrueNAS Cron Task and updates a Hub that runs as a custom app: it verifies the release with the signed manifest, pins `repository@digest` through the middleware (the compose document goes over stdin, never argv), stops the app, snapshots the Hub dataset, waits for sustained readiness of the candidate image and, on failure, restores in the order stop, `zfs rollback`, previous compose, start, then quarantines the digest. A journal reconciles a killed run first on every tick, also outside the window. The candidate runs read-only (`MINION_MAINTENANCE=readonly`, new: the Hub answers 503 to anything that could change state) until it has proved itself, and the restore pins the verified previous digest. Administration > Updates displays the host status, saves a browser-admin-only opt-in schedule, and queues an exact expiring update through bounded request/status files. Trial startup serves health probes only; the executor records a durable forward-only decision before normal traffic starts, so later recovery cannot erase acknowledged writes. See [Hub updater for TrueNAS](docs/install/hub-truenas-updater.md).
- **One simple command to add a Linux or macOS Worker.** The Add worker result starts with `curl -fsSL <release>/install.sh | MINION_JOIN='mnj1-…' sh -s -- --join` (the versioned installer of the Hub's own release over HTTPS; the token is in the environment of `sh` only) and the same without the token, which asks for it at a masked prompt on `/dev/tty`. A folded "Verified variant" downloads the installer to a private file and runs it only if its SHA-256 equals the digest in the signed release manifest of that tag (the Hub verifies the manifest's signature, like `minion update`). Both pass the Worker's name (`--name`) and say that all tmux sessions are shared (`--share none|later` keeps them private); the prompted one clears an exported `MINION_JOIN`. The verified variant also gives `install.sh` the SHA-256 of the signed `checksums.txt`, so the archive is authenticated too, and its exit status is the installer's. They are offered only when the Hub's release has an `install.sh` with `--join` (v0.17.0 and later; a development build shows the manual commands), never contact GitHub while the update check is off, and the digest lookup runs in the background (the page never waits for it). `install.sh` refuses to run unless its last line was reached, and says "finished" when a join completes.
- **`install.sh --join [--share all|none|later]`** installs the binary (verified as before) and then runs the installed `minion` by absolute path as `worker up --join - --interactive-replace`, with the token on standard input of that one process (from `MINION_JOIN`, or a masked prompt on `/dev/tty`). It needs tmux and refuses to run as root. Without `--join` the installer behaves as before. The script now runs from its last line, so a cut-short download runs nothing.
- **`minion worker up --join` on a machine that already has a Worker:** with `--interactive-replace` (used by `install.sh`), `--replace` or `--keep` it first looks at the target read-only (enrolled, configured, paused or running), prints the account, state path, name, Hub address and Hub key words, and asks on the terminal "Replace it with <new Hub>? [y/N]". No (the default) changes nothing and exits 0. `--replace` and `--keep` answer for scripts; with neither and without a terminal the command refuses and names them. Replacing is a transaction: the old Worker is stopped and a private copy of its profile is kept, the profile is cleared of all trust settings (pairing, share choice, Hub settings including `hub_fingerprint`, and the pause marker), the join runs, and the copy is deleted only when the new Worker is live (waiting for approval counts). On any failure the old profile is restored and the old Worker started again. Callers that give none of the flags, such as the tray, keep their behaviour.

### Changed

- **Long commands are folded** on Add worker and Invitations: a keyboard-operable disclosure shows the first three lines, with a Copy button that stays visible and copies the whole text. If the browser refuses the clipboard, the disclosure opens and the whole text is selected. Tokens and fingerprints are never cut, and the token-bearing result is no longer a live region (a short status line announces it instead).
- **A join command with the token inside needs a key that expires.** Add worker keys are one-use; an administrator who picks "Unlimited" now gets only the token and the masked command (no keyed command blocks).
- **Android Worker, Phase 1 (Go and native binaries).** The Worker runs as a managed host on Android: the settings `tmux_binary` (the absolute tmux executable every tmux call uses: run, status, setup and the local commands), `managed_host` (`android`) and `tmux_config` (the fixed tmux configuration, default `/dev/null`). In the Android mode every tmux call passes `-N` and `-f <fixed config>` (no command starts a server that nobody supervises), the private `tmux_socket` is required, the sessions stay on the `tmux` wire kind with the fixed reason `android_managed` and are reported as hidden (the Hub policy for hidden sessions applies; the refusal message names the Android app), the pairing code is shown only through the owner-checked local status (`pairing`: code, expiry, the Worker words and the Hub words as presented; never on the console or in the log), and binary self-update (`minion update`, the Hub update) is refused. The three settings are given by the supervisor in the environment at every start and are never saved to the config file.
- **Interrupted join recovery.** A join that was killed between the enrollment commit and the save of the Hub address now finishes: the next `worker up` saves the Hub address and the checked fingerprint from the committed enrollment, and a credential-free `worker run` connects to the Hub of the enrollment instead of staying in Solo mode.
- `worker up --configure-only --non-interactive-share <choice> --join -` works on a fresh state with pipes only: the first-run gate checks the managed tmux binary, never the one on PATH.
- **Native build for Android** (`scripts/android/build-native.sh`, `android/native/versions.lock`, the reusable `.github/workflows/android-native.yml` that `ci.yml` calls): the cgo Worker (`CGO_ENABLED=1`, NDK r28c clang, cgo resolver), tmux 3.8 with libevent and ncurses linked in, and a terminfo database, for arm64-v8a and armeabi-v7a at API 29, with sources pinned by SHA-256 and the ELF headers checked (ABI, PIE, `/system/bin/linker(64)`, DT_NEEDED closure of Android system libraries, 16 KiB LOAD alignment).

### Fixed

- The release resolves the image digest once and signs, verifies and publishes that exact digest; the pre-publish check fails if the signed manifest names another digest than the smoke-tested one.
- Worker connection shutdown no longer waits for a stalled local log during the online transition or handshake teardown.

- **Administration > Updates:** Check now shows the answer without a manual reload (it waits for the check, up to 20 seconds, then reloads the page; a slower check reloads the page every 5 seconds for at most 2 minutes).
- The startup summary names the run mode once (it said "background (background (shell login))").

## v0.16.0

Released 2026-11-20.

### Fixed

- **The Hub key words are always shown in full.** The top bar cut the six words after 34 characters (and hid them on phones), which defeated comparing them with a Worker. They are never shortened now and have their own row under the top bar; everywhere else (invitation and join results, popover, Workers list) the words wrap at their hyphens instead of scrolling sideways. A tray MISMATCH line also shows the words.
- **Workers list:** an offline Worker no longer shows a second "Offline" next to its Forget button; the buttons line up with the row.
- **Invitation keys and join commands**: after "Create the key" (and "Create the join command") the panel now starts with a note that the invitation is saved and listed until it expires, is used or is revoked, and that only the secret text cannot be shown again. A Done button at the top and the bottom goes back to the page, the new key shows in the list at once, and the key field is as wide as the panel so the whole key is visible.

### Changed

- **Copy buttons everywhere**: the join token and every join command on the Add worker page, and the Hub fingerprint in the header popover, now use the same copy icon as the rest of the Hub. The README and the install guides show one-line installs and standalone commands in code blocks, which GitHub gives a copy button.
- **Worker onboarding** starts the Worker in the background and prints its live state and identity words. On Linux without systemd, the Worker starts at shell login and supports `worker down` and `worker start`. Run `worker up` again to move a foreground Worker into the background. Use `--foreground` for an attached terminal.
- **Add worker** keeps the one-time credential out of background process arguments and generated Compose files. The native commands ask what to share on a terminal. Without a terminal the Hub commands share all sessions (`--non-interactive-share all`); the wizard default is all too. Under sudo you can choose the invoking user's sessions or root's.
- **Terminal dependencies** are checked before setup. The Unix installer installs missing tmux through the platform package manager, and the Windows installer installs missing psmux through WinGet. See [upgrading an old tmux](docs/install/worker-linux.md#upgrading-an-old-tmux) for distributions shipping a version below 3.2.

### Changed

- The Worker works with tmux 3.0 and newer (was 3.2), so the tmux of Ubuntu 20.04, Debian 11 and the Orange Pi images is enough. CI now also tests tmux 3.0a. With tmux older than 3.2 the Worker makes its tmux socket owner-only (older tmux creates it group-writable), refuses the keys C-2 and C-? (older tmux sends other bytes for them) and warns when tmux is older than 3.1c (CVE-2020-27347: install your distribution's security updates). On tmux 3.0 a session whose name contains a tab or newline is listed but cannot be opened.

## v0.15.0

Released 2026-11-20.

### Added

- **`minion worker start`**: starts the installed Worker through its manager (the Windows logon supervisor, the systemd unit, the launchd agent); a running Worker is left alone, and without an installation it points to `minion worker up`.
- **`minion worker pause` and `resume`**: one saved choice, until resumed. A pause closes the Hub link and gates reconnect, automatic pairing and key retirement before it reports success; local control and open terminal sessions keep working, a restart keeps the pause, only a running Worker pauses, and `worker status` shows it (`paused`).
- **`allow_new_sessions`** (`minion worker config set allow_new_sessions off`): a local block of new sessions for every origin (Hub, API keys, `mn`, MCP, local commands), enforced where sessions are created; the Hub cannot lift it. `worker status` shows `new_sessions` (`unknown` when a running Worker cannot confirm it). New error code `new_sessions_blocked` (and `paused`).
- **`minion worker up --join -`** reads the join token from standard input; nothing else changes (sharing as with `--join <token>`). `worker up` saves `allow_new_sessions` only when given by flag or environment. See [Control a Worker from the command line](docs/guides/worker-control.md).
- **Desktop tray `minion-tray`** (Windows, Ubuntu desktop, macOS Intel and Apple Silicon), a separate opt-in download built by the `tray` workflow: status, Start, Stop, Pause/Resume, Hub address and six key words with a prominent MISMATCH, Hub setup (token on stdin), session picker, new-session block. Every item runs a `minion` command; see [Desktop tray](docs/guides/tray.md). `minion`, its packages, the image and the armv7 build gain no GUI dependency; `make lint` checks it (`scripts/check-headless.sh`).
- **Compliance monitoring** (`compliance_monitoring` = `off`, `actions`, `output`, `full`; Hub, live, in the Log export settings, off by default). Sends what happens in sessions through the Hub to the OpenTelemetry log sink as `minion.session.action`, `.output` and `.input` events: who did which operation, the screens and received pipe turns that were returned, and at `full` the text, keys, answers, tasks and messages that were sent. Needs the otel sink on with an https (or loopback http) endpoint and follows `otel_level`; Minion's secret formats are masked before long text is split into chunks. Session pages show a banner and `minion` prints a line to standard error while it is on. Local typing and unread screens are not captured; text sent through Minion is recorded as sent. See [Compliance monitoring](docs/guides/observability.md#compliance-monitoring).

## v0.14.0

Released 2026-11-19.

**Windows: upgrade with care.** Releases up to 0.13.1 installed the Windows Worker as a LocalSystem service that ran a `minion.exe` your programs can change. From this release the Worker runs as you, started at logon; remove the old service first as described in [the Windows guide](docs/install/worker-windows-preview.md#move-from-the-localsystem-service).

### Added

- **Autoscroll on every session view** (full page, the side panel, the panes): a box next to "Input goes to …" (or in the screen bar for people who can only view), on by default. On, the newest line of the screen stays in view after every update; off, the screen keeps the position you scrolled to. The choice is remembered in this browser.
- **New session and Forget in one row.** On the Worker page and in the Actions column of the Workers list, the buttons sit side by side; Forget asks for confirmation (with what forgetting does) before it removes the Worker.
- **Worker traffic log** (`worker_traffic_log=metadata`, Hub and Worker, set independently): one record per frame between the Hub and its Workers on the op, ca and ev streams, with direction, Worker, stream, frame type, op, request id, size and, on a result, its duration and outcome; never a body. To `local`, `syslog` and/or `otel` (`worker_traffic_log_to`) at a fixed info level, never the in-memory log; the Hub can narrow it to some Workers (`worker_traffic_log_workers`) and switches it live. See [Worker traffic log](docs/guides/observability.md#worker-traffic-log).
- **Worker traffic metrics** (`otel_metrics` = `off`, `basic`, `detailed`, Hub, live) over OTLP/HTTP to the OpenTelemetry endpoint: connections, Workers online, WebSocket payload bytes (L1) and application frame bytes and counts (L3) by direction and stream, ops, calls, stream admission and pipe turns; `detailed` adds per-Worker series (first 500 Workers, then an overflow series) and connection and op durations. See [Worker traffic metrics](docs/guides/observability.md#worker-traffic-metrics).
- **Log export to syslog and OpenTelemetry** (Hub and Worker). Each sink has its own switch, endpoint and level (`syslog`, `syslog_endpoint`, `syslog_level`; `otel`, `otel_endpoint`, `otel_level`), independent of `log_level`. Syslog: RFC 5424 (facility local0, UTF-8 BOM, the MSG is one JSON object within `syslog_max_bytes`, default 2048) over `udp://`, `tcp://` or `tls://` with octet counting, CA file and optional client certificate (mutual TLS). OpenTelemetry: OTLP over HTTP (protobuf, gzip) to `<otel_endpoint>/v1/logs`, or the standard `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` / `OTEL_EXPORTER_OTLP_ENDPOINT`; headers from the Hub secret `otel_headers` or the Worker file `otel_headers_path` (`OTEL_EXPORTER_OTLP_HEADERS` is ignored with a warning). Logging never waits for a sink (bounded queues, 5 s deadlines, reconnect with backoff); sink problems are reported on standard error only, once a minute. Guide: [log export](docs/guides/observability.md), collector example `docs/examples/otelcol-minion.yaml`.
- **What leaves the machine is masked first.** The generated initial admin password and the pairing code stay on the console (same level and text as before) and never reach a sink; secret attribute names, URL credentials and queries, pairing codes and Minion's own API keys (`mn_`), invitation keys (`mnk_`) and join tokens (`mnj1-`) are masked in messages and attributes, values are capped in size. The in-memory Worker log (`worker_logs`) now also masks `mn_`, `mnk_` and `mnj1-` secrets.
- **Hub settings: Log export section saved as one change**, checked as a whole before it is stored and applied at once without a restart (the old sink's queue is dropped, so nothing queued for an old endpoint or credential is sent with a new one). `settings_set` accepts `changes` (several keys, all or nothing, one transaction with its audit rows); a refused combination stores nothing. `hub_diagnostics` reports `sinks` (destination, level, sent, queued, dropped by reason, last error); `minion worker status` shows them too (`log_sinks` in `--json`).
- **Safe live changes:** `settings_list` reports a `revision` per setting and a change may name it; a settings page loaded before someone else's change is refused instead of undoing it. A configuration that cannot be applied switches both sinks off and the status says why. A batch with a secret value is read from standard input only (`--changes -`). OTLP redirects are not followed and collector error texts are never shown or logged. Administration > Diagnostics shows the sinks.
- **Worker:** the sink settings are flags (`--syslog`, `--syslog-endpoint`, `--otel-headers-path`, ...), variables and config-file keys; `worker up` checks them as the service will see them before it saves anything, saves relative file paths absolute, and the service uses them. An enrolled Worker exports with its Worker id as `service.instance.id` and `minion.worker.id`. A sink setting that does not validate never stops a Worker or the Hub: both sinks stay off and the status says why. Certificate and key paths use `MINION_..._PATH` variables (for example `MINION_SYSLOG_CA_PATH`).

### Changed

- **The Hub's `log_level` from Administration > Hub settings now applies, at once.** Before v0.14.0 a `log_level` stored in the panel did nothing; the Hub read only `MINION_LOG_LEVEL` and `-v`. The order is `MINION_LOG_LEVEL`, then the panel, then `-v` / `MINION_VERBOSE`, then `info`.
- Dependencies: `go.opentelemetry.io/otel/sdk/metric` v1.47.0 and `otlpmetrichttp` v1.47.0 (traffic metrics); `go.opentelemetry.io/otel/sdk/log` v1.47.0, `otlploghttp` v0.23.0, `contrib/bridges/otelslog` v0.21.0, `otel/sdk` v1.47.0 (only in `internal/obs`; no gRPC).

### Security

- **The Windows Worker runs as you, never as LocalSystem.** Up to 0.13.1, `minion worker up` (elevated) installed the Worker as the LocalSystem service `MinionWorker`, which ran the `minion.exe` from the user's profile (`%LOCALAPPDATA%\Programs\minion`, where `install.ps1` puts it): any program running as that user could replace the file and run code as SYSTEM at the next service start. Now `minion worker up` on Windows, in a normal terminal and without an administrator, writes the value `MinionWorker` into the user's own Run key (`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`) and starts the Worker: at each logon the Run entry starts `minion worker launch`, a supervisor that runs `minion worker run` as the user without a console window, starts it again after a failure (5 s, doubling up to a minute) and at once after a self-update (exit 75), and ends with `minion worker down`. The Worker serves the user's psmux sessions; its output goes to `worker-launch.log` in the state directory. `minion worker up` refuses an elevated prompt (the Worker would run with administrator rights). An existing LocalSystem service is reported by `minion worker status`, refused by `minion worker up` (exit 21, with Windows' own commands: disable the service, stop it, check it stopped, `sc.exe delete`, check it is gone) and, only on an account that is always administrator (no separate elevated prompt), removed by `minion worker up` with the same steps (prefer the Windows commands: they never run the profile's `minion.exe` with administrator rights); started, the old service now ends at once instead of running the Worker as SYSTEM. The LocalSystem install path is gone. See [moving from the LocalSystem service](docs/install/worker-windows-preview.md#move-from-the-localsystem-service).

## v0.13.1

Released 2026-11-18.

### Added

- **Check now on Administration > Updates.** The button starts a check of GitHub at once and the page shows "checking GitHub now…" until the answer is in (at most one call a minute; a sooner press shows the last answer). The page also shows when the check last ran and why it failed, if it did. New admin operation `hub_update_refresh` (POST only); `hub_update_check` also reports `checked_at`, `checked_channel` and `check_error`.

- **The Hub's identity in view everywhere.** Every signed-in page shows the Hub's fingerprint words in the top bar, left of the theme switch; a click or tap opens the words and the 52 characters (on narrow screens the button shows only the icon). `minion worker up`, `down`, `pair`, `join` and `reset` first print the words of the Hub key the Worker pinned, for example `Hub key: word-word-word-word-word-word (compare with the Hub's top bar)`, and MISMATCH when the Worker refuses the Hub's key.

### Fixed

- **Check now never makes a request or a Hub stop wait for GitHub**: the check runs in the background and ends with the Hub.
- **A changed `update_channel` is checked at once.** Before, the Hub kept the answer of the old channel until the next daily check, and the Updates page showed the new channel next to it, for example "latest … v0.11.0 (up to date)" while v0.13.0 was out. The Hub now notices a change of `update_channel` or `update_check` within 15 seconds and checks again (at most one GitHub call a minute, so within about a minute); until then the page says it is checking the new channel and offers neither the old answer nor an update to it.

## v0.13.0

Released 2026-11-18.

### Changed

- **New look of the Hub web UI ("Console").** Light and dark themes with an emerald accent for primary actions and live states, status colours by meaning (green online/live, amber working or waiting, red errors, grey idle or offline), a distinct icon per navigation item, sidebar groups, a sticky top bar, a mobile layout, and a new logo and favicon. The theme switch is three icon buttons (System, Light, Dark) instead of a list. Every menu item, page, form and action of v0.12.0 is kept; the checklist used to verify this is [the Hub UI map](docs/architecture/hub-ui-map.md).
- **Easier to use, all in the browser:** a page and section search in the top bar; sortable table headers that keep their order across live updates (also remembered per tab); a click anywhere on a Worker row opens the Worker (Ctrl/Cmd or middle click: new tab); help popovers next to headings and fields; copy buttons beside commands, fingerprints, keys and URLs; local filters with removable chips on Users, API keys and Invitations; relative times with the exact time on hover; Hub settings mark unsaved rows, offer Reset and warn before leaving with unsaved changes; password show/hide and a match hint; busy labels on buttons while a request runs; empty states that name the next step. Audit sorts the rows of the current page and its date fields use date pickers (same field names and formats).
- **Removing a stored secret in Hub settings asks first** (for example the OIDC client secret); Save and Remove of the same secret cannot run at once.

## v0.12.0

Released 2026-11-18.

### Added

- **Add a Worker in one step.** The Add worker page replaces the panel "Give the Worker this Hub's fingerprint" with a form (optional name, validity, 1 hour by default) that creates a one-time invitation key and shows, once, a **join token** (`mnj1-...`) and the ready commands: `minion worker up --join <token>` (Linux, macOS), `minion.exe worker up --foreground --join <token>` (Windows), a Linux system-service variant that passes the token to sudo through a private file (`MINION_JOIN_FILE`), one `docker run` with `MINION_JOIN` and the Hub's own release, a Compose project, and the same with separate `--server`, `--hub-fingerprint` and `--invite-key` for older Workers. The token holds the Hub URL, the full Hub fingerprint and the one-time key (base64url of a canonical JSON payload); the Worker connects only to the Hub with that fingerprint and enrolls with the key, which works once and expires. Blueprints: the Docker Swarm join token and `kubeadm join --discovery-token-ca-cert-hash`; no new cryptography. The fingerprint panel for pairing with a code moved into the same section. See [add a Worker in one step](docs/guides/pairing.md#add-a-worker-in-one-step).
- **Worker setting `join`** (`--join` on `worker up` and `worker run`, `MINION_JOIN`, `MINION_JOIN_FILE`; never the config file). It sets `server`, `hub_fingerprint` and `invite_key`; a different value of one of them given by flag or environment (an empty `--server` included), or saved in the Worker's config file, is an error that names both sources, before anything is sent or written. A token that is given but empty is an error. The token is a secret: never saved, printed or logged; on the command line the Worker warns that it is visible in the process list. `minion worker join` and `pair` refuse a join token with a pointer to `worker up --join`.
- **Pairing requests** (like NetBird's peer approval). A Worker that waits with a pairing code appears under **Pairing requests** on the Workers page and on Add worker: announced name, source address, waiting since, the Worker fingerprint (words and 52 characters) and the public pairing id. An administrator admits it with one click after checking that the Worker's console shows the same Worker fingerprint and this Hub's words (the dialog shows both); the Hub enrolls exactly the key the request presents and the Worker joins the administrator's space approved. **Reject** removes the request; the Worker shows that it was rejected and a new code, and the same key is not listed again for 10 minutes. New admin-only operations `pairing_requests_list`, `pairing_request_admit`, `pairing_request_reject` (API, MCP, audit `worker.pair_admit`, `pairing.reject`). A Worker offers a request only with `hub_fingerprint` set or a Hub TLS certificate its computer trusts for the Hub's host name on the connection that carried the upgrade (no redirect, no HTTP proxy); otherwise only its code pairs. Each request shows, and its admission must name, the Hub key its handshake was answered with; a Worker that comes back to a committed pairing is not listed (it completes with its owner's code). Guide: [pairing](docs/guides/pairing.md#admit-a-waiting-worker-pairing-requests), guarantees: [security](docs/security.md#pairing-requests).

### Changed

- **Every invitation command pins the Hub.** The commands shown for a new invitation key add `--hub-fingerprint <52 characters>` (the fingerprint in the key), and the Compose project sets `MINION_HUB_FINGERPRINT`. The Compose projects also pass `MINION_SHARE_EXISTING` (give it on the first start: `MINION_SHARE_EXISTING=later docker compose up -d`), which a container Worker needs to start.
- **Compatibility:** `--join` and `MINION_JOIN` need Worker v0.12.0; an older Worker refuses `--join` as an unknown flag and ignores `MINION_JOIN`. The page shows the separate flags for older Workers (v0.11.0 or later for `--hub-fingerprint`).
- **The code box shows the Hub that answered.** Without `hub_fingerprint`, the box shows "Hub fingerprint: <six words>" of the Hub that answered, "confirmed by the pairing code: the Hub shows the same words on Workers > Add worker", and the Worker fingerprint; the old "NOT CHECKED ... stop, and start again with --hub-fingerprint" text and the matching log warning are gone. The code confirms the Hub: the CPace session id is the hash of both hellos, which carry the Hub's key. The paired box says "Confirmed by the pairing code" (or "Admitted on the Hub without the code"). The Hub check stays `not verified` in the status and on the Hub, as before. With `hub_fingerprint` set the box is unchanged.
- **The Hub sends its hello at once in pair_code mode** (before the code is claimed), so that a waiting Worker can show its words; the Worker's first CPace message follows and the Hub waits for the claim or the admission. Wire protocol 3.0 is otherwise unchanged: one new frame `pair.admit` and one new hello feature `pair.admit`, used only between a 0.12 Hub and a 0.12 Worker. A 0.11 Worker pairs with a 0.12 Hub by code as before (it is not listed as a request); a 0.12 Worker pairs with a 0.11 Hub by code, and its box then has no Hub line.

### Fixed

- **A Hub-triggered update is no longer rolled back because you restarted the Worker by hand.** The update crash guard counted every start of the new binary that had not been committed yet (5 minutes with a live Hub connection) as a failed start; three of them within 10 minutes restored the previous binary. While the Hub was unreachable, or after the Hub removed the Worker, a few Ctrl+C restarts were enough to roll back a working release. The guard now counts starts like systemd-boot and Android A/B updates: a run that stops cleanly (Ctrl+C, `minion worker down`, a service stop, also while it is still starting) takes its start back once every module stopped without an error, so only starts that crash, fail or hang count. An update commits only after the Worker started every module. A failed install of a newer update puts the guard of the running, uncommitted update back, and a removal of the pairing during the trial (a signed revoke of the Hub, a reset) is recorded so that a rollback never restores it. A Worker that is not enrolled (removed by the Hub, or waiting for a pairing) commits the update at once, like a quarantined one: it works as intended, and a rollback would restore the pre-migration database and lose a pairing made meanwhile. An unreachable Hub still does not commit. The rollback log line now says why ("the updated Worker failed to start (3 starts within 10m0s that neither stopped cleanly nor stayed connected to the Hub for 5m0s); restored the previous binary").
- **Windows: no Worker left running behind the prompt after a rollback.** A foreground Worker that rolled back at start-up started the restored binary detached and exited: the shell showed its prompt while that Worker kept running, Ctrl+C no longer stopped it, and the next `minion worker up` failed with "the Worker state is in use by another process ... worker.lock". The restored binary now runs in the same console and the first process waits for it (the state lock is released first) and exits with its exit code; Ctrl+C stops the running Worker, and a Ctrl+C during the restore ends the process without starting the restored binary. Linux and macOS already replace the process in place.
- **A new code after an expired or cancelled one** (A40). When the Hub ended the wait because the code expired, the Worker kept the old code until its own timer ran out and only logged "the pairing code expired; the Worker shows a new one"; it now shows the new code at once, in one box with the reason. The reason of a new code is no longer lost when the next attempt cannot reach the Hub, and a start after an interrupted pairing whose code expired says "The code of the interrupted pairing expired. Use this new code." in the box of the new code.


## v0.11.0

Released 2026-11-18.

### Added

- **Hub fingerprint as six words.** The Hub and Worker fingerprints are also shown as six words from the BIP39 English word list (not a BIP39 mnemonic; the list is embedded, MIT licence) for the first 66 bits of the fingerprint, next to the 52 characters. Input takes six words (separated by `-`, spaces or commas, any case, the first four letters of each word are enough) or the 52 characters; all six words are always compared. Copy-ready values use the 52 characters.
- **Give the Worker the Hub it may pair with.** Worker setting `hub_fingerprint` (`--hub-fingerprint`, `MINION_HUB_FINGERPRINT`, config file). `minion worker pair`, `join`, `setup`, the `up` wizard and `worker up` with the sharing choice given (`--share-existing ... --server ...`, first pairing) in a terminal without it ask "NEW HUB - ENTER ITS FINGERPRINT" before any network check; `skip` pairs without the check. The Worker compares the Hub's root key before the pairing code is used: another Hub gets "HUB FINGERPRINT DOES NOT MATCH - NOT PAIRED" and nothing is stored. `join` and the wizard save the fingerprint with the address. An unattended Worker without it still pairs on first use, with a warning, and is shown as "not verified".
- **`minion worker verify-hub <fingerprint>`** checks a paired Worker against the value from the Hub host: a match is recorded; a mismatch is stored as a quarantine: the Worker does not connect, also after restarts, until `verify-hub <52 characters>` of the paired key or `--forget` (the setting `hub_fingerprint` never ends it). The command reports that a running Worker disconnected only once it confirmed it, and changes nothing while an older Worker (before 0.11) runs on the state directory (stop it with `minion worker down`). `--forget --pinned <52 characters>` removes the pairing (like `ssh-keygen -R`), removes `invite_key` from the config file and records the removal, so a start does not enroll again from an invitation key that is still configured. On a paired Worker `hub_fingerprint` is compared at every start in the same way; a value that names the key the Worker was checked with, or any key it moved through since by verified signed master-key rotations, connects with a warning to update it.
- **`minion worker status`** shows the Hub fingerprint (words and full), the **Hub check** (`not verified`, `matched the fingerprint you gave`, `from the invitation key`, or `DOES NOT MATCH ...`), the Hub identity alarm, the TLS path and the Worker fingerprint (words and full); `--json` has the same fields.
- **TLS path** (information only): the Worker reports whether the certificate it saw has the key the Hub serves (`keys_match`), another TLS endpoint is in between (`keys_differ`), the Hub received plain HTTP (`plain_to_hub`), the Hub does not report it or states no key for the connection (`unknown`; a malformed statement never fails the connection) or the connection is plain (`none`), with the certificate's name, issuer and whether this computer trusts it. Log line `hub connection` (`tls_path`) and a warning when the path changes.
- **`minion hub identity --words`** prints the words, the 52 characters, ready lines for a Worker (`minion worker join ... --hub-fingerprint ...`, `MINION_HUB_FINGERPRINT=...`, `minion worker verify-hub ...`) and the Hub's `TLS key pin`. The Hub logs `hub identity` with `fingerprint_words` and `fingerprint` at start, after every activation and daily. The web UI shows the words and the 52 characters on the identity page, Add worker, a created invitation key, a pending Worker and the approve dialog. `minion hub worker approve` accepts six words (pending Workers only).
- **CLI and MCP: TLS key pin.** A certificate error names the real reason and prints the presented key pin. New setting `hub_tls_pin` (`--hub-tls-pin`, `MINION_HUB_TLS_PIN`; one or more `sha256//<base64>`, separated by `;`) replaces the certificate check; a different key is a hard error. In a terminal the CLI may offer to trust the key: type the exact pin to save it for that Hub's origin (`hub_tls_pins`, one entry per `scheme://host:port`; a pin saved for one Hub never replaces or serves another, and a malformed entry is an error). With a pin or a CA file set, a plain `http://` Hub URL is refused (also loopback).
- Guides: [pairing](docs/guides/pairing.md#give-the-worker-the-hub-fingerprint), [when you do not want to rely on the proxy](docs/guides/pairing.md#when-you-do-not-want-to-rely-on-the-proxy), [what is protected](docs/security.md#trust-without-certificates).

### Changed

- **A paired Worker whose Hub identity changes** (another key, or a master-key rotation record that does not verify) keeps its pairing, keeps retrying, does not connect, prints "HUB IDENTITY CHANGED - NOT CONNECTING" once and shows the alarm in `minion worker status`.
- **Invitation keys and `hub_fingerprint`** must name the same Hub when both are given; otherwise the Worker stops before anything is sent. An invitation key protects against a proxy only when it reaches the Worker without passing through a page the proxy can rewrite.
- **The paired box** shows the owner first ("Not your account? Run: minion worker reset"), then the Hub fingerprint, whether it matched, the TLS path and the Worker fingerprint.
- **Compatibility:** wire protocol 3.0 is unchanged (one optional welcome member, `hub_tls`); the Worker database gets migrations 0010 and 0011. The Worker states its Hub check in the hello facts; the Hub keeps the last report with the Worker (Hub migration 0027), and its approval page shows "not verified" for a Worker that did not check the Hub, also while it is offline, and "unknown" for one that has not reported yet. A quarantined Worker, or one whose pairing was removed with `--forget`, counts as a good self-update: the crash guard never rolls it back to a release that cannot enforce that. The Hub's TLS listener no longer offers TLS session resumption (the served key must be known per connection). A 0.11 Worker works with a 0.10 or 0.9 Hub (TLS path `unknown`; use the 52 characters of `minion hub identity`, which has no `--words` there). An older Worker refuses `--hub-fingerprint` as an unknown flag and ignores `MINION_HUB_FINGERPRINT` silently. **Upgrade the Hub first.** Then run `minion hub identity --words` on the Hub host and `minion worker verify-hub <52 characters>` on each Worker, or add one `MINION_HUB_FINGERPRINT` line per Compose file.
- No new cryptography. The handshake still awaits an independent cryptographic review.

## v0.10.0

Released 2026-11-17.

### Added

- **No more hidden sessions by surprise.** A Worker reports what hosts its sessions (tmux, psmux or ConPTY) and whether a new session would be hidden from you, that is, not visible in your own `tmux ls` / `psmux ls` (Windows ConPTY inside the Worker, a private tmux socket, root's tmux server under a service manager), with the reason (a fixed reason code and text: no paths, user names or program output leave the Worker before it has checked the Hub). The Workers list and the Worker page show it ("Sessions: psmux (visible)", "ConPTY inside the Worker (hidden): psmux is not installed (winget install psmux)").
- **Hub setting `hidden_sessions`** (`MINION_HIDDEN_SESSIONS`, live): `user-controlled` (default), `allowed` or `disabled`. With `user-controlled` each user allows hidden sessions in **Account > Sessions** (off by default). The choice is account-wide, so `account_prefs_set` takes the person's own signed-in browser session or an API key that holds manage; an administrator acting as someone cannot change it (`account_prefs` reads it with any key). A refused `session_create` names the Worker, the reason and the exact fix; the New session buttons are shown disabled with the same text. The refusal is decided on the facts of the very connection that would get the request. Workers older than v0.10.0 do not report their host: on Windows they count as hidden (they may use ConPTY) and the refusal says to update them; on Linux and macOS they are not refused. Workers older than v0.9.0 report neither host nor OS, and nothing in their hello tells Windows from Linux: during a mixed-version rollout their session host is unknown, which counts as hidden when `hidden_sessions` is `disabled` and is allowed otherwise (so that a Hub-only upgrade does not block every old Linux Worker); their Worker page shows "session host unknown (update the Worker)".
- **`minion worker status`** shows how the running Worker runs (foreground console, Windows service, systemd or launchd service), its session host with the visible/hidden reason, and why it cannot list its sessions when that fails.
- **Windows: a foreground Worker warns about the Windows service.** When `MinionWorker` is also installed and running, or set to start at boot, `minion worker up --foreground` says that it serves only hidden ConPTY sessions and keeps a Worker connected after the console closes, with service-specific commands in an elevated PowerShell (`sc.exe stop MinionWorker`, then `sc.exe delete MinionWorker`; a stopped service that starts at boot: `sc.exe delete MinionWorker` or `sc.exe config MinionWorker start= demand`). The check only queries the service control manager, with the status and the configuration read separately.
- **The Worker page explains an empty session list**: "Waiting for the first session list", "Listing the sessions failed (as of the last connection)" with a fixed reason (the Worker reports the state of its listing when it connects) or "No visible sessions on this worker".
- **Worker setting `sessions_visible`** (`auto`, `yes`, `no`; Linux and macOS): says whether new tmux sessions are visible to the person. The Docker Compose example sets `yes` while it mounts the host user's tmux socket; a self-contained container Worker uses `no` (`auto` treats only the tmux server inside the Minion image as hidden: a `minion` installed by hand in a container you work in, such as a Coder workspace or a dev container, serves your own tmux server like on a host). With `auto`, a container Worker on the documented host-socket mount `/tmux/default` counts as visible, so a v0.9.3 Compose file without the setting keeps working after the update. Under a service manager `auto` judges the default tmux socket as seen by the service (the reason says so); when your shell uses another `TMUX_TMPDIR` or socket, set `tmux_socket` and `sessions_visible` (see the Linux install guide).
- **Worker debug logging**: `minion worker up --debug` (also `worker run`, or `MINION_DEBUG=1`) logs at debug level, with new debug lines for the session host choice (psmux path and where it was found, version, why ConPTY), every session listing whose result changed (count, sessions psmux cannot address), the share filter, the event stream, self-update steps and the restart path, the service detection, and the Hub connection (URL, proxy, TLS peer certificate subject, issuer and SHA-256 fingerprint, protocol).
- **Remote debug** (`--allow-debug-remote`, `allow_debug_remote`, `MINION_ALLOW_DEBUG_REMOTE`; off by default): the Worker keeps its recent log lines in memory, and its owner or an administrator can switch debug logging on for 1 to 1440 minutes (it switches itself off) and read the last lines through the Hub: the **Debug** panel on the Worker page, or the operations `worker_debug` and `worker_logs`. Every call is audited. A Worker that does not allow it refuses with the command to allow it. After an owner change the Hub sends `worker_debug` and `worker_logs` only to a connection welcomed under the current owner (otherwise "the Worker is reconnecting after an owner change; try again", and the stale connection is closed), and the Worker clears its in-memory log when a welcome names another owner. Dial, download and update errors show every URL as scheme and host only, in the local log, the in-memory log and the update status (no user information, even with an unescaped `@`, no path, no query).

### Fixed

- **Windows self-update with psmux**: the "sessions would end on the restart" refusal now applies only to ConPTY sessions; psmux sessions survive a Worker restart and no longer block an update.

## v0.9.3

Released 2026-11-16.

### Added

- **`minion worker down`** stops the running Worker of this user, the opposite of `worker up`: a foreground Worker over its control socket, a service through its manager (systemd user or system unit, launchd, Windows service). When it needs rights it does not have, it prints the exact command (for example `sudo systemctl stop minion-worker@<user>.service`).

### Changed

- **One confirmation, on the screen**: a refused send (a shell, an open dialog, a busy agent) shows one "Send anyway" button in the result, no pop-up; after it, sending on that page goes without asking until you leave or reload it ("Allowed until you leave this page"). The "Send without asking" checkbox says when it is always allowed by this browser's setting.
- Messages that tell you to stop or reset a Worker print the full command (`minion worker down`, `minion worker reset`).

### Fixed

- **Self-update inside a container**: only a Worker that runs from the Minion image (`/ko-app/minion`, or `MINION_IN_CONTAINER=1`) is told to pull a new image; a binary installed by hand in any container updates itself like on a host.
- **Windows foreground self-update keeps the console**: the old process stops cleanly, then runs the new binary in the same console and waits for it, so Ctrl+C stops the Worker and `minion worker up --foreground` can start again (before, the new Worker ran on in the background and held the state lock).

## v0.9.2

Released 2026-11-16.

### Added

- **Forget a Worker** (Worker page → Forget this Worker, owner or administrator): removes any Worker, approved or not, online or offline. The Worker is told to forget this Hub (its pairing is wiped, its sessions keep running) and must be paired again to come back.
- **psmux on Windows**: a Windows Worker that runs as you (`minion worker up --foreground`) serves your psmux sessions (psmux 3.4.0 or later, tmux for Windows): they show up in the Hub, survive Worker restarts and updates, and stay attachable with `psmux attach`. Every pane is addressed through its session (psmux numbers panes per session), paste buffers go to that session's server, and a write is checked against the pane of the same session. `session_host` chooses `auto` (default: psmux when installed and the Worker is not a service), `psmux` or `conpty`. Plain PowerShell or cmd windows outside psmux stay invisible.
- **First run offers psmux**: a foreground Windows Worker in a console without psmux asks once whether to install it with `winget install psmux` (`psmux_offer`).

### Known limits

- **psmux**: session names that psmux cannot address literally (starting with `%`, `@`, `$` or `=`, or containing `:`, `.`, quotes, `#` or `;`) are not served, and a program argument that is a psmux command separator (`;`) is refused. On psmux the check that the pane still runs the reviewed program and the paste are two requests (psmux 3.4 runs `if-shell` that way), not one as with tmux: a program that exits in that moment can receive the text in the shell that follows it.

## v0.9.1

Released 2026-11-16.

### Added

- **Send without asking** (session page header and Worker page → Sending): text, keys and the task go out at once, also to a shell, an open dialog or a busy agent, without the "Send anyway" button and its second confirmation. Per session or for all sessions of a Worker (the Worker switch shows when only some sessions have it). Kept in this browser; a dialog answer is still checked.

### Changed

- **Minion control is easier to use**: "Add a master session" lists only the Worker's shared sessions, with a filter, and says so when there is none (no free-text name); the matrix is compact and labelled; "Who can control this session?" is one list of Worker / session and answers as soon as one is chosen.
- **Worker names start with their owner**: a new Worker is named `<owner>-<name>`, where `<owner>` is the owner's username without an e-mail domain, in lower case, with dots and underscores as dashes (`patrick.romatowski@example.com` → `patrick-romatowski-asus-w11`); the rest is the name the Worker asks for, its short host name by default. Existing Workers are renamed once by the upgrade (a rename that would collide is skipped), a rename keeps the prefix, and a reassigned Worker takes its new owner's prefix.
- **Session lists show `worker/session`**, so sessions with the same name on several Workers are told apart.

### Security

- **A session that ends or stops being shared loses its control settings**: when the Hub sees it end (or the Worker no longer lists it after a reconnect), its master nomination is deleted and it is taken out of session-limited acceptances and migrated limits; a limit that loses its last session allows nothing (it never falls back to the whole Worker or to "accepts all Workers"). A new terminal under an old name then starts as a slave session. Limit: a session that ends and comes back under the same name while the Hub is down is not detected (the Hub knows sessions by name only).

## v0.9.0

Released 2026-11-16.

### Added

- **Update Workers from the Hub**: the Workers page shows each Worker's release (`v0.8.2 → v0.9.0` when it is older than the Hub) and, for administrators, **Update** and **Update all outdated**. The Worker installs the Hub's exact release with the same signed, checksum-verified updater as `minion update` (no downgrade, protocol range checked), restarts by itself (systemd, launchd, the Windows service, or in place in the foreground) and keeps the previous binary: a new release that fails to start three times within 10 minutes is rolled back. A Worker installed by a package, in a container or with `remote_update off` says why it cannot update itself. Workers report their release, OS and architecture in the hello (additive). New ops `worker_update`, `worker_update_status` (admin only).
- **The Hub updates itself in Docker (opt-in)**: with the overlay `deploy/compose/hub.self-update.yaml` (Docker socket, channel tag `MINION_TAG`), **Administration > Updates** offers **Update the Hub to vY**. The Hub verifies the release, pulls the image by the digest recorded in the signed release manifest (new in 0.9.0: `image`), refuses when connected Workers would lose their protocol, and lets a helper container replace it: the data directory is copied first, the new container keeps the old settings and volumes, and a release that is not ready within two minutes is rolled back. Setting `self_update` (`auto`, `off`). New ops `hub_update_check`, `hub_update` (admin only; `hub_update` not with an API key).
- **Version in the left rail and a daily release check**: the bottom of the left rail shows the Hub's release; administrators see a second line `vX → vY` (linked to the release notes) when a newer release exists in the channel. The Hub checks GitHub once a day (`update_check`, on by default; `off` contacts nothing) and follows `update_channel`: `minor` (default, patches of the running X.Y), `major` or `latest`. The answer is kept in memory; pages never call GitHub.
- **Minion control: master and slave sessions, two-sided consent** (Access > Minion control, administrators): a session controls sessions on other Workers only when it is a nominated **master session** and the target Worker **accepts control from** its Worker (or from All Workers); every other session is a **slave session**, the default, and no Worker accepts anybody by default. **User-managed** (on by default) can be turned off per Worker so that people and API keys no longer reach its sessions. The screen saves every click at once with Undo, shows a matrix of who accepts whom, and answers "who can control this session?". 0.8 session-control grants are migrated unchanged (master sessions limited to their old targets); Administration > Session control leaves the navigation and `session_control_set` with targets is refused (use the new ops). Ops `control_list`, `control_set_worker`, `control_set_master`, `control_set_accept`, `control_check`. Guide: [Minion control](docs/guides/minion-control.md).
- **Minion for AI agents**: `minion --help` starts with a line for agents, and `minion llm-help` prints the operating guide (detect, install, pair, sessions, MCP, Minion master). The repository is a plugin marketplace for Claude Code (`/plugin marketplace add patrick-1984/ai-minion`, `/plugin install minion@minion`) and Codex (`codex plugin marketplace add patrick-1984/ai-minion`): the `minion` plugin brings the same guide as a skill and, in Claude Code, `/minion:setup` to install minion and pair a Worker with the user's consent. New guide: [AI agents](docs/guides/agents.md), with the **Minion master** (a session with a session-control grant; nothing is a master by default).
- **Thin Workers (preview)** in C for OpenWrt routers and ESP32 chips (`clients/`): they speak the Worker protocol 3.0, so this Hub serves them unchanged; enroll once with an invitation key, nothing on the device expires. OpenWrt packages of about 50 KB (shell sessions), ESP32 firmware with a command console (GPIO, ADC, PWM, I2C, Wi-Fi), a serial-console bridge and the device log. Released separately as prereleases `thin-v*` (`thin-v0.1.0-preview.1`); design in `docs/architecture/proposals/thin-workers.md`.
- **psmux evaluation (spike)**: a Windows CI job runs the tmux adapter against psmux v3.4.0 (sessions that survive a Worker restart work); psmux is not enabled yet: the blockers (pane ids per session, argv handling, key files) and the next steps are in [docs/architecture/proposals/psmux.md](docs/architecture/proposals/psmux.md). `version.CheckTrustedExecutable` checks that a helper executable is safe to run as a service.

### Changed

- **Sharing is easier with many sessions, and nothing is shared by default**: the Worker page's Sharing panel lists the sessions in a table with a **Shared** checkbox each, **All** and **None** buttons, (without JavaScript the panel works as before). The setup wizard's default is now "none" and its session list takes `all` and `none`; the install guides use `--share-existing none` and explain choosing in the Hub and `minion worker config unset share_existing`.
- **Hub settings in sections**: Administration → Hub settings groups the settings into sorted sections (Server and network, Sign-in and accounts, Single sign-on, Workers and invitations, Messages between sessions, Updates, Logging and troubleshooting, Storage) with jump links and a filter box; `settings_list` reports each setting's `section`.

### Fixed

- **Pairing is easy to follow on the Worker console**: the pairing code, where to enter it and the Worker fingerprint stand in a box of `=====` lines instead of between log lines; after pairing, and while the Worker waits for approval, a second box repeats the fingerprint, and the Hub's approve dialog asks to compare it with that box.

## v0.8.2

Released 2026-11-15.

### Added

- **One-line install** for every platform: `curl -fsSL https://github.com/patrick-1984/ai-minion/releases/latest/download/install.sh | sh` (Linux, macOS; `| sudo sh` installs into `/usr/local/bin`) and `[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; irm https://github.com/patrick-1984/ai-minion/releases/latest/download/install.ps1 | iex` (Windows preview). The scripts check the archive against `checksums.txt` and are signed release assets like `bootstrap.sh`.
- **Troubleshooting**: every command takes `-v`/`--verbose` (or `MINION_VERBOSE=1`) for debug logs (an explicit `--log-level`/`MINION_LOG_LEVEL` wins), with debug lines for the Worker's Hub connection, the Hub's request scheme decision, refused API requests, op routing and call streams; `minion worker status --json` adds `worker_id` and `approval`; new admin operation `hub_diagnostics` and page **Administration > Diagnostics** (version, uptime, public URL, trusted proxies, connected Workers, and how the Hub sees the current request). See [troubleshooting](docs/guides/troubleshooting.md).

### Changed

- A Worker that runs with a Hub address but no pairing and no invitation key (for example `minion worker up --foreground --share-existing all --server <url>`, also on Windows) now shows a pairing code by itself and connects once the code is entered in the Hub; before it only idled as "not enrolled".
- Hub identity: a Hub certificate is valid for 10 years (3650 days) by default and at most 3650 days (was 180, at most 400), so a normal deployment never has to re-issue it. The Workers page shows the certificate badge only from 30 days before expiry, and then says what to do.
- Hub identity page: behind an HTTPS reverse proxy that the Hub does not trust, a passphrase operation answered `tls_required` offers the button "I am behind a trusted HTTPS reverse proxy — continue" (fresh sign-in, CSRF, same-origin, JSON and lockout rules stay). The correct fix remains `MINION_TRUSTED_PROXIES` plus `X-Forwarded-Proto`.

### Fixed

- Hub identity page: the State card is a readable label/value grid again.
- Administration > Session control: sessions of all Workers are listed concurrently within the 2 s limit, so a stalled Worker no longer hides the sessions of the others ([#13](https://github.com/patrick-1984/ai-minion/issues/13)).

### Upgrade notes

- **Upgrade the Workers before the Hub's next certificate re-issue**: Workers older than 0.8.2 refuse a certificate longer than 400 days. A new 0.8.2 Hub issues a 3650-day certificate when its passphrase is first set, so pair only 0.8.2 Workers with it. After all Workers run 0.8.2, re-issue once (Administration > Hub identity) to get the 10-year certificate; nothing else needs attention after that.
- Protocol stays 3.0.

### Known limitations

- Follow-ups: [#22](https://github.com/patrick-1984/ai-minion/issues/22) (install.ps1 edge cases), [#23](https://github.com/patrick-1984/ai-minion/issues/23) (auto pairing with a concurrent `worker pair`), [#26](https://github.com/patrick-1984/ai-minion/issues/26) (debug log details).

## v0.8.1

Released 2026-11-15.

### Changed

- Compose: `deploy/compose/hub.yaml` takes the first administrator's password from `MINION_ADMIN_PASSWORD` in `.env` instead of the file `admin_password.txt` (used only on the first start; `MINION_ADMIN_PASSWORD_FILE` still works). Write it single-quoted into a `.env` readable only by you; see [Hub in Docker](docs/install/hub-docker.md).

## v0.8.0

Released 2026-11-15.

This release adds **session control**: an administrator can let chosen controller sessions (for example an AI agent running in a tmux session on a Worker) list, read and type into sessions on other Workers, from the Hub's web UI. See [session control](docs/guides/session-control.md).

### Added

- New admin page **Administration > Session control** and operations `session_control_list` / `session_control_set`. A grant names a controller session (Worker + session name) and its targets: **All**, or chosen Workers and/or sessions. No session has a grant until an administrator creates one; removing or reassigning a Worker deletes the grants of its sessions (Hub migration 0024).
- From a controller session, `minion`, `mn` and `minion mcp` (no `MINION_HUB_URL` needed) reach the granted targets through the local Worker and the Hub: `workers_list`, `sessions_list --hub-worker <id>`, `session_snapshot`, `session_capture`, `send_text`, `send_keys`, `set_task` and `answer`. Writes through MCP still need `--allow-writes`. `minion mcp` now also exposes `workers_list`.
- The effective permission is the grant (read, operate, message) ∩ the controller Worker owner's current permissions, checked on every call. A granted session's requests are accepted by target Workers without `pipe_accept_from` configuration; preview-only and the share selection still apply. Sessions without a grant behave as before, including call keys.

### Security

- A grant is keyed by the session name, which the controller's host reports and the Hub does not verify: any process of the Worker's user can use it, so a grant effectively applies to the controller host, and "All" reaches every Worker its owner may reach. See [security](docs/security.md).

### Upgrade notes

- Protocol stays 3.0; 0.7 and 0.8 connect to each other. Session control needs the Hub, the controller Worker and the target Workers on 0.8.0. A 0.7 target keeps its `pipe_accept_from` rule (the default `none` refuses a controller's writes; reads still work), and a 0.7 Worker daemon refuses the new forwarded requests of a 0.8 client, so nothing is sent to a same-named local session.

### Known limitations

- `workers_list` lists only Workers the grant reaches as a whole; take the id of a Worker reached through single sessions from its page in the web UI.
- The Session control page skips sessions of Workers that do not answer within 2 seconds ([#13](https://github.com/patrick-1984/ai-minion/issues/13)).

## v0.7.1

Released 2026-11-13.

### Fixed

- `minion hub identity` on a data directory without a Hub identity now says that the identity is created when the owner sets the Hub passphrase (`minion hub identity set-passphrase` or the banner in the web UI), instead of the 0.6 wording "when the Hub first starts".

## v0.7.0

Released 2026-11-12.

This release replaces the single plain Hub identity key with a two-tier identity: a master (root) key sealed with a passphrase that only the owner knows, and a short-lived operational key certified by it. It changes the network protocol to 3.0 and needs an owner action after the upgrade: see Upgrade notes.

### Security

- The Hub's root key is stored only sealed (`root.key.age`, age with scrypt) under an owner passphrase of at least 14 characters. The passphrase is never stored or logged. The plain 0.6 `identity.key` is sealed and removed when the owner sets the passphrase.
- The Hub signs its connections with an operational key that carries a 153-byte certificate from the root key (default validity 180 days, warnings from 30 days before expiry). Every certificate has a new operational key. Workers enforce the certificate's expiry themselves and refuse a certificate whose serial is lower than one they have seen.
- New admin page "Administration > Hub identity" and commands `minion hub identity status|set-passphrase|reissue|rotate-master|change-passphrase`. The two channels have different rules. On the web every passphrase operation needs an administrator who signed in within the last five minutes (fresh re-authentication) and HTTPS (the Hub's TLS, a trusted reverse proxy that reports HTTPS, or the management listener). The commands use the local admin socket `admin.sock` in the data directory instead: only the Unix user that owns the data directory (the user that runs the Hub) and root can use it, and there is no web re-authentication, CSRF or HTTPS rule because a browser cannot reach it. Both channels ask for the passphrase, are audited, and limit wrong passphrases per hour and lock after five failures, separately for the web and the terminal. The web refuses a passphrase equal to the signed-in administrator's local login password (only when the account has a local password); the commands do not check that.
- A Worker revoke is signed by the operational key of the session; a Worker that retires itself keeps the certificate ratchet, so an old certificate cannot make it forget its enrollment.
- Pairing can be resumed after a lost answer with the same code, and the owner can re-issue pairing for a Worker that never connected (10-minute window).
- Backups hold the sealed root (never the plain one, from the moment the passphrase is set) and the operational key; restore is two-phase and validates the identity per state.

### Upgrade notes

- Protocol 3.0 only (release manifest range `3.0..3.0`). Hub and Workers must all be upgraded; a 0.6 Worker is refused with `proto_incompatible` and retries.
- Order: take an encrypted backup of the 0.6 Hub, upgrade the Hub, set the passphrase (web banner or `minion hub identity set-passphrase`) — the Hub serves no Workers until then — then upgrade the Workers. A new Hub (no 0.6 identity) also serves no Workers until the passphrase is set. `minion update` on a 0.6 Worker only checks protocol compatibility when you pass `--hub-proto-range`; keep the order yourself. Existing pairings and `mnk_` invitations keep working.
- Recommended: rotate the master key once after all Workers have connected, because 0.6 backups hold the old root in plain form. A rotation revokes all unused invitations.
- There is no recovery for a forgotten passphrase; keep it outside the Hub.
- A Hub that sets `MINION_INFRA_INVITE_KEY_FILE` before it has a root key (a new Hub, before the passphrase is set) refuses to start; set the variable after the passphrase.

### Added

- `MINION_MANAGEMENT_LISTEN` (setting `management_listen`): an optional loopback plain-HTTP listener, the only place on the web side where the Hub accepts a passphrase without HTTPS. The local admin socket used by `minion hub identity` is a second place that needs no HTTPS, because it is not a network listener.
- `minion hub worker repair-pairing <worker>` and the REST operation `worker_pairing_reissue` re-issue pairing for a Worker that has never connected, with a button on its Worker page.
- New error codes `hub_cert_expired` (503), `reauth_required`, `reauth_unavailable`, `tls_required` and `passphrase_invalid`.

## v0.6.3

Released 2026-11-12.

### Fixed

- `minion worker status` opens the Worker database read-only and never runs migrations, so running it while a Worker starts can no longer make the Worker fail with `database is locked`; the Worker also retries a contended database setup within its normal busy timeout.
- Timing-sensitive tests (pairing, turn channel, keepalive, session retirement, enrollment) now synchronise on the event they wait for instead of a fixed timeout, so they no longer fail on slow CI machines.

### Added

- `docs/architecture/proposals/hub-identity-v2.md`: the draft design for the two-tier Hub identity planned for 0.7.0 (tracking issue #3).

## v0.6.2

The first published release of 0.6. The `v0.6.0` and `v0.6.1` tags exist but were never published as releases (their install smoke tests failed); everything below applies to 0.6.2.

Released 2026-11-11.

This release tightens how Workers, API keys, accounts and backups are authorized and protected. It changes the network protocol: see Upgrade notes before updating.

### Security

- Workers can no longer send to other Workers of the same owner without an explicit grant. A Worker's own identity now reaches only its own sessions. To allow cross-Worker messaging, give the sender a Worker-bound API key (`call_api_key_file`) and let the receiver accept it (`pipe_accept_from`).
- Every message-class request that reaches a Worker now carries an origin that the Hub derives (user, API key, or Worker). A Worker refuses a missing or malformed origin and records the origin in its local audit log.
- An API key with the `manage` permission can now be granted only on "everything". Narrower keys can no longer reset passwords, change roles or deactivate accounts. Existing narrow keys with `manage` keep working for everything else but are refused these account operations.
- Newly enrolled Workers (by invitation, pairing code or infrastructure key) start as pending. A pending Worker can connect but receives no operations until its owner or an administrator approves it. Existing Workers are approved by the migration.
- Invitations are bounded: non-administrators cannot create unlimited invitations (maximum one week), and reusable invitations need a use limit (default 10, maximum 100). Existing non-administrator invitations are capped by the migration. Infrastructure key files now have an expiry (`infra_invite_key_days`, default 30 days from first load; changing the setting does not change an existing key, so rotate the file secret or revoke the key), a use counter and sticky revocation.
- Access follows the person. Losing an identity-provider role no longer leaves orphaned access: API keys, sessions and Workers of an account without a grant are inert until a valid sign-in restores a role. Password reset and password change now revoke the account's API keys. A key being created while credentials change is refused.
- Administrator roles from an identity provider are granted only when a refresh token is available, and are re-checked at least hourly. Administrators without a usable token are suspended at start-up and audited.
- Hub backups are encrypted by default (age, passphrase). Restore validates the archive completely in a private directory before it creates or changes the destination, checks that the identity key matches the database, and enforces size and work-factor limits.
- Loading the Hub or Worker identity key now checks owner, mode and symlinks (reparse points and ACLs on Windows).
- Updated to Go 1.27.4, `golang.org/x/net` v0.62.0 and `golang.org/x/crypto` (fixed pseudo-version). `govulncheck` reports no known vulnerabilities.

### Changed

- Network protocol is now 2.0. Version 1.x peers are refused in both directions; there is no fallback.
- API keys expire after 90 days by default. Administrators can create a key without expiry with the `never` option (the "Never" choice in the web form, `never` in the API); it cannot be combined with an explicit expiry.
- `minion hub backup` requires `--passphrase-file FILE` or `--unencrypted`. `minion hub restore` takes `--passphrase-file` for encrypted archives and `--max-size BYTES` to change the size limit (default 64 GiB). Plain archives from earlier versions still restore.
- `minion hub user reset-password` and the web form accept `--keep-api-keys` to keep keys on a reset. A password change always revokes keys.
- The Worker's welcome message now carries a stable owner id next to the display name.
- The Worker local audit log records the origin of each request (migration, see below).
- Release workflow and manifest sample use protocol range `2.0..2.0`.

### Added

- Worker settings `call_api_key_file` (environment `MINION_CALL_API_KEY_PATH`, flag `--call-api-key-path`) and `pipe_accept_from` (`none` by default, `owner-workers`, or a comma list of Worker ids or fingerprints). Both are read at Worker start and cannot be changed by any Hub operation.
- `minion hub backup --passphrase-file` / `--unencrypted`; `minion hub restore --passphrase-file` / `--max-size`.
- Worker approval in the web UI (with fingerprint, host name, source address and a pending banner), through the REST API (`worker_approve`) and `minion hub worker approve <fingerprint|id>`. Approving by Worker id needs only the manage action on that Worker; approving by fingerprint also needs read, because the Worker is looked up first.
- `.github/dependabot.yml` for Go modules and GitHub Actions.

### Fixed

- A Worker started without a name on a host with a long host name no longer refuses to start: the default name is the short host name, cut to 64 characters.
- `bootstrap.sh` run as root no longer refuses its own cached binary: the binary is written by the script itself instead of keeping the owner recorded in the archive.
- Windows CI: test fixtures now use private file permissions, and the service fixture passes `--share-existing`. Production permission checks are unchanged.
- A running keyless call stream now ends when its owner loses access, instead of continuing until it finishes.
- Starting a user act-as session for an account without any grant is refused, and an active one ends when the target loses its grants.
- A failed or cancelled restore leaves an absent destination (and the parent directories it created) absent.

### Upgrade notes

1. Protocol 2.0: upgrade the Hub and all Workers together. A 1.x peer cannot connect to a 2.x peer, so mixed versions are not supported. Workers keep their enrollment and pin; no re-enrollment is needed.
2. New Workers need approval. After a new Worker enrolls, approve it in the web UI, with `minion hub worker approve <fingerprint|id>`, or with `minion hub worker approve <id>` using an administrator API key. Scripts and container setups that enroll and immediately operate a Worker need this extra step (see the Docker and pairing guides). Existing Workers are approved automatically.
3. Backups: scripts that run `minion hub backup` must add `--passphrase-file FILE` (a private file, mode 0600, owned by the running user, at most 4 KiB) or `--unencrypted`. Keep the passphrase separately from the backup; it cannot be recovered. A backup contains the Hub identity key, so disclosure of a decrypted backup is a Hub identity compromise and requires replacing the Hub identity and enrolling the Workers again.
4. API keys: keys created without an expiry now expire after 90 days. Existing keys are unchanged. Review long-running automation and set a longer expiry or ask an administrator for a key that never expires.
5. Password reset and change revoke API keys. Use `--keep-api-keys` on a reset if the keys must survive. Automation that relies on a user's key must be reissued after a password change.
6. Identity-provider administrators need a refresh token. Configure the provider to issue one (for example the `offline_access` scope) and have each administrator sign in again. Without it the account loses administrator rights (the audit log shows `role.suspend`) until it has one. Local administrators are unaffected.
7. Narrow keys with `manage`: such keys can no longer be created, and stored ones are refused password reset, role change and deactivation. Create an "everything" key if you need these operations.
8. Cross-Worker messaging: on the receiving Worker set `pipe_accept_from` (for example `owner-workers`), and on the sending Worker set `call_api_key_file` to a private file holding a Worker-bound API key; restart both Workers. Without these settings Workers can message only themselves.
9. Migrations run automatically at start and are forward-only. The Hub migrations (0019 and 0020) give a local user grant to accounts that have a password, suspend identity-provider administrators without a usable refresh token and record this in the audit log (0019), and add the approval state of Workers, approving every existing Worker and capping existing non-administrator invitations (0020). The Worker migration (0008) adds an origin column to the local audit log. Take an encrypted backup before upgrading; there is no downgrade.
10. Build tooling: Go 1.27.4 is required to build from source.

## v0.5.0 (not released)

Minion brings terminal sessions together through a Hub and its Workers, or runs locally in Solo mode.

- Open a session from its row to see the live screen and controls. Enter sends a message; Shift+Enter adds a line break. The focused Keys area sends navigation and editing keys to the session.
- Follow messages and reliably captured replies in Conversation. Delivery uncertainty is preserved, and writes are never replayed automatically.
- Configure Worker sharing, invitations, scoped API keys and optional OpenID Connect sign-in. MCP is read-only by default.
- Install the Hub or Worker using the guides in the README. The release provides verified package and image paths.

Windows Worker support is a preview. Reply capture requires a supported agent and tmux 3.8 or later on a suitable terminal screen. The CPace implementation has not received a formal external cryptographic audit. See the security guide for trust and deployment boundaries.
