# Sign in with OIDC

Back to the [README](../../README.md).

The Hub can sign users in through an OpenID Connect identity provider (IdP) and give them roles from a claim in the ID token. Local accounts keep working next to it: the first administrator is always a local account, so you can fix the IdP settings if they are wrong.

## What the Hub needs from the IdP

- A **confidential client** that uses the authorization code flow. The Hub uses PKCE (S256), `state` and `nonce`.
- The **redirect URI**: the Hub's public URL plus `/auth/oidc/callback`, for example `https://hub.example.com/auth/oidc/callback`. Behind a reverse proxy the public URL is `MINION_PUBLIC_URL` ([reverse proxy](reverse-proxy.md)); register exactly that address.
- A **claim that carries the roles**, usually a group list such as `groups`, in the ID token (not only in the userinfo response). Many IdPs release group claims only when a scope asks for them; add that scope to `MINION_OIDC_SCOPES` (the default is `openid profile email`).
- Two groups, or two claim values, one for administrators and one for users.
- **A refresh token, if you want roles to be re-checked in the background.** The Hub does not ask for one by itself: it sends only the scopes in `MINION_OIDC_SCOPES`. Many IdPs issue a refresh token to a confidential client only when the scope `offline_access` is requested (and allowed for that client, sometimes with a consent step); others issue one without it. Look in your IdP's documentation for how it issues refresh tokens, enable that for the Minion client, and add `offline_access` to `MINION_OIDC_SCOPES` when the IdP requires it. See [Background role updates](#background-role-updates).

## Configure the Hub

OIDC turns on when an issuer is set. With environment variables (one provider):

```sh
MINION_OIDC_NAME=SSO
MINION_OIDC_ISSUER=https://idp.example.com/application/o/minion/
MINION_OIDC_CLIENT_ID=minion
MINION_OIDC_CLIENT_SECRET_FILE=/run/secrets/minion_oidc_client_secret
MINION_OIDC_ROLE_CLAIM=groups
MINION_OIDC_ADMIN_VALUES=minion-admins
MINION_OIDC_USER_VALUES=minion-users
MINION_OIDC_SCOPES="openid profile email groups offline_access"
```

| Variable | Meaning |
| --- | --- |
| `MINION_OIDC_ISSUER` | Issuer URL of the IdP. The Hub fetches its discovery document from it. |
| `MINION_OIDC_CLIENT_ID` | The client id. |
| `MINION_OIDC_CLIENT_SECRET_FILE` | A file with the client secret. A secret is never taken from the command line; `MINION_OIDC_CLIENT_SECRET` also exists, but a file keeps it out of the process environment. |
| `MINION_OIDC_ROLE_CLAIM` | The ID token claim that carries the roles, for example `groups`. |
| `MINION_OIDC_ADMIN_VALUES`, `MINION_OIDC_USER_VALUES` | Comma-separated claim values that give the administrator role and the user role. |
| `MINION_OIDC_NAME` | The name on the login page ("Sign in with SSO"). |
| `MINION_OIDC_SCOPES` | Space-separated scopes. Add `offline_access` where your IdP needs it to issue a refresh token. |
| `MINION_OIDC_TIMEOUT` | Deadline of every call to the IdP, a Go duration such as `10s` (1s to 2m). |
| `MINION_OIDC_CA_FILE` | A PEM file with the private CA that signed the IdP's certificate. Prefer it to the next line. |
| `MINION_OIDC_TLS_INSECURE_SKIP_VERIFY` | Do not verify the IdP's TLS certificate. Insecure: the Hub shows a permanent warning to administrators while it is on. |
| `MINION_OIDC_REFRESH_INTERVAL` | How often the Hub re-checks the roles of OIDC accounts that have a refresh token, default `24h` (1m to 720h). |

Restart the Hub after you change environment variables. The same settings, and more than one provider, are managed in the Hub as an administrator: **Admin**, **OIDC**, or from the command line with `minion oidc_provider_set` and `minion role_rule_set` against the Hub ([API keys and MCP](api-keys-and-mcp.md)). A setting that is set in the environment is shown as locked in the panel.

## Roles fail closed

- The Hub reads **only** the configured claim. A claim that is missing, empty or malformed gives no role, and a claim whose values match neither list gives no role. **No role means no access**: the sign-in is refused. A user whose group is not listed cannot get in.
- The claim may be one string or a list of strings; other values are ignored.
- Roles are set at each sign-in from the ID token of that sign-in. Between sign-ins they change only as [described below](#background-role-updates).
- Local grants and Worker pairings are never changed by the IdP.
- **Show code** on the Invitations page, which shows an unused invitation code again, sends an account of an IdP through the IdP again every time (`prompt=login`, `max_age=0`); the page the sign-in returns to shows the code. A session that is merely signed in shows nothing ([invite a Worker with a code](pairing.md#invite-a-worker-with-a-code)).
- **An account without any grant has no access.** If an account loses all its IdP roles and holds no local grant, its browser sessions, API keys and Worker identities stop working at once (the account, its keys and its Workers are not deleted). The next valid sign-in that gives a role restores everything. A local grant (for example the user role of an account that also has a local password) is never removed by the IdP and keeps its access.
- **Admin needs a refresh token.** The Hub grants the IdP admin role only when the IdP issued a refresh token at that sign-in (or one is stored), because only a refresh token lets the Hub notice the removal later. Without one the person gets the other roles they match, or a message that explains the problem when admin was their only role. Allow `offline_access` (refresh tokens) for the client at the IdP.

## Background role updates

Removing a person from the group at the IdP takes effect in the Hub in one of two ways, and only the first is automatic:

- **With a stored refresh token:** the Hub re-checks the roles of every OIDC account that holds a refresh token, once per `MINION_OIDC_REFRESH_INTERVAL` (24 hours unless you set it; not instantly). Accounts that hold an IdP **admin** role are re-checked at least **every hour**, whatever the interval. It exchanges the refresh token and reads the roles from the fresh ID token the IdP returns, so the IdP must return an ID token with the role claim on a refresh. If the IdP permanently rejects the token, the person's IdP roles are suspended and their browser sessions end until they sign in again. An IdP that cannot be reached changes nothing, and the next pass tries again.
- **Without a refresh token:** an account whose sign-in did not return a refresh token is **not** refreshed in the background. Its roles are renewed only at its next sign-in, so a removal at the IdP shows up only then.

**Upgrading from 0.5:** at the first start of 0.6 the Hub suspends every existing IdP admin grant whose account has no stored refresh token (local grants stay; one `role.suspend` audit event per account). **Recovery: the person signs in again.** The admin role returns if the IdP issues a refresh token at that sign-in; if it does not, enable refresh tokens for the client first.

When access must end **at once**, or for an account without a refresh token, do not rely on the IdP: deactivate the user in the Hub (**Admin**, **Users**, or `minion user_deactivate`). Do not assume background updates are on because OIDC sign-in works: sign-in succeeds without a refresh token.

Test it with your IdP before you depend on it: sign in a test person who is in the user group, remove them from that group at the IdP, wait for the refresh interval (set `MINION_OIDC_REFRESH_INTERVAL=1m` for the test, and restart the Hub), and check that their access ends. If it does not, the IdP did not issue a refresh token for the client: check the client's settings and `offline_access`, and sign in again, because only a sign-in stores a token.

## Staying signed in

A browser session has an idle lifetime (`session_ttl`, default 2 hours; every action of the person extends it, background polling does not). When it has run out for a session that was started with OIDC, the person's next page load (a refresh, a link) goes through the identity provider with `prompt=none`: while the person is still signed in at the identity provider, it signs them in again without a prompt (a new session, roles from the fresh claims) and returns to the same page; otherwise the Hub's sign-in page is shown. Ending the person's session at the identity provider therefore prevents a later silent sign-in; a Hub cookie that already exists keeps working while it is used in the foreground (its idle end slides, up to the absolute end below). To end access at once, deactivate the user in the Hub. An OIDC session ends 7 days after the sign-in in any case. The identity provider must support `prompt=none` (OpenID Connect Core; authentik, Keycloak and the large providers do); one that does not answers with an error, and the person sees the sign-in page. Details: [browser sessions](../security.md#browser-sessions).

## Workers that register themselves

A Worker without an invitation code can register itself with a sign-in at the identity provider ([pairing](pairing.md#register-a-worker-by-a-sign-in)). The Hub uses its existing client for it: the same client id, secret and issuer checks as the browser login, and nothing new is configured on the Hub. Self-registration through a provider is off until an administrator lists the e-mail domains whose accounts may register Workers (**Identity & sign-in**, **Domains allowed to register Workers**; `oidc_registration_policy_set`; or `MINION_OIDC_REGISTRATION_DOMAINS` for the provider of the `MINION_OIDC_*` settings). Only an account with a verified e-mail address (`email` and `email_verified=true`, from the ID token or, when it lacks them, from the provider's UserInfo answer for the same subject) in one of these domains files a request. The device sign-in asks for the scopes `openid email`; the sign-in on the Hub page asks for the scopes of `MINION_OIDC_SCOPES`.

The sign-in runs in one of two ways:

- **Device login.** The Hub runs the OAuth 2.0 Device Authorization Grant (RFC 8628) with its client: it asks the provider for a sign-in code, the machine shows the provider's address and the code, and the Hub polls the provider until the person signed in. The provider must announce a device authorization endpoint (https) in its discovery document, and allow the device grant for the Hub's application. The page shows for each provider whether it announces device login.
  - **authentik**: the device grant needs a device code flow on the brand of the Hub's application (**System**, **Brands**, the brand, **Device code flow**).
  - **Keycloak**: in the client of the Hub, turn on **OAuth 2.0 Device Authorization Grant** (**Clients**, the client, **Settings**, **Capability config**).
  - Any other OpenID provider that offers the grant works the same way; nothing is specific to one product.
- **The Hub page.** When the provider announces no device login, refuses the device request (the grant is not allowed for the Hub's application), fails, or the sign-in code expires before anybody signed in with it, the machine shows the address of a Hub page instead, and the person signs in there through the Hub's normal login with this provider (the same redirect URI, `/auth/oidc/callback`). This sign-in makes no Hub session.

A person can also sign in first, on the Hub's public page `/register`, and get a code for a machine that is set up later ([pairing](pairing.md#register-a-machine-from-the-browser-first)). That sign-in uses the providers and domains above and runs through the Hub's normal login with the provider (the same redirect URI and scopes); it makes no Hub session either.

A refusal at the provider (the person declined) is shown on the machine and does not change the way of signing in. The Hub keeps no token of a registration sign-in. The approval of a request, and who becomes the owner of the Worker, are in [pairing](pairing.md#register-a-worker-by-a-sign-in).

## Linking to existing accounts

An account made by an IdP sign-in is identified by the pair (issuer, subject), not by name or e-mail address. By default a first sign-in never attaches to an existing local account by e-mail address. An administrator can allow linking by e-mail address for a provider, for chosen domains, with `oidc_link_policy_set` (off by default), and can detach an identity again with `identity_detach`. `admin_link_consent` controls whether an e-mail link into an administrator account is allowed at all; it is off by default.

## Check it

Open the Hub's login page: it shows "Sign in with SSO" (or the name you set). Sign in with a person who is in the administrator group, and with one who is in no listed group: the second must be refused. A failed sign-in ends on an English error page, and the attempt is recorded in the audit log (**Admin**, **Audit**); neither contains a secret.
