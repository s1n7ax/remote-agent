# Deploying Sprintmind on a DigitalOcean droplet

The flake ships an example host, `nixosConfigurations.droplet`
(`nix/hosts/droplet.nix`), and a DigitalOcean custom image of it,
`packages.x86_64-linux.do-image`. The image is built on your machine, so the
2 GB droplet never runs an installer (no nixos-anywhere).

The app binds `127.0.0.1` only. `tailscale serve` publishes it on the tailnet
over HTTPS (port 443, previews on 8443). The firewall opens only Tailscale's
UDP port, plus SSH (key-only) until you close it.

## 1. Adjust the host (optional)

Fork the repo or copy `nix/hosts/droplet.nix` into your own flake and set:

- `droplet.sshKeys` — extra root SSH keys (keys picked when creating the
  droplet are fetched from DigitalOcean's metadata anyway).
- `services.sprintmind.autoDeploy.flake` — the flake auto-deploy follows,
  e.g. `github:<you>/sprintmind#droplet`.
- `services.sprintmind.publicURL` / `previewURL` once you know the
  tailnet name (`https://remote-agent.<tailnet>.ts.net`, `:8443`).

### Why the example host says `remote-agent`

The app was called remote-agent before. The example host is a server from that
time, so its host name, its data folder and its secrets folder keep the old
name: its web address and its data depend on them
([ADR 0020](adr/0020-the-old-name-stays-where-stored-data-depends-on-it.md)).
The commands in this guide use the same names.

A new server has nothing to keep. Change this in `nix/hosts/droplet.nix`
before its first start, and use your own names in the commands below:

- `networking.hostName` — e.g. `"sprintmind"`. Tailscale makes the web address
  from it, so choose it now: later, a new address is a new app to every device.
- `services.sprintmind.dataDir` — remove it, and the data goes to
  `/var/lib/sprintmind`.
- `services.sprintmind.openrouterKeyFile` — your own secrets folder, e.g.
  `/var/lib/secrets/sprintmind/openrouter-key`.
- `services.sprintmind.githubTokenFile` — remove it. You add GitHub tokens in
  the app, and the service does not start while a file named here is missing.
- `users.users.sprintmind.uid`, `users.groups.sprintmind.gid` and
  `systemd.services.sprintmind-auto-deploy.after` — remove them. They only
  carry the old server over to the new name.

### A server from before the rename

Its options are called `services.sprintmind` now. A configuration that still
sets `services.remote-agent` stops the update before it changes anything, and
the message says what to write. Set `services.sprintmind.dataDir` to
`"/var/lib/remote-agent"`, which holds the server's data. Give the user
`sprintmind` the ids of the user `remote-agent` (`id remote-agent`), like the
example host does; without them, systemd changes the owner of every file in the
data folder at the first start.

## 2. Build the image

```sh
nix build .#do-image
ls result/   # nixos-image-digital-ocean-*.qcow2.gz
```

Building needs x86_64-linux (or a remote builder) and a few GB of disk.

## 3. Upload it as a custom image

Web UI: **Backups & Snapshots → Custom Images → Upload Image**, pick the
`.qcow2.gz`, distribution "Unknown", choose a region.

Or with `doctl` (the file must be reachable by URL, e.g. a public object in
Spaces):

```sh
doctl compute image create sprintmind-nixos \
  --region fra1 \
  --image-url https://<bucket>.fra1.digitaloceanspaces.com/nixos-image-digital-ocean.qcow2.gz \
  --image-distribution Unknown
doctl compute image list-user   # wait for status "available"
```

## 4. Create the droplet

A Basic 2 GB / 1 vCPU droplet from the custom image, in the image's region,
with your SSH key selected:

```sh
doctl compute droplet create sprintmind \
  --region fra1 --size s-1vcpu-2gb \
  --image <custom-image-id> --ssh-keys <key-fingerprint>
```

The host turns on zram swap (`memoryPercent = 100`, zstd) so agents and
`nixos-rebuild` builds fit into 2 GB.

## 5. Join the tailnet

```sh
ssh root@<droplet-public-ip>
tailscale up            # prints a login URL
```

For unattended joins, create an auth key in the Tailscale admin console, put
it in a root-only file and set
`services.sprintmind.tailscale.authKeyFile = "/var/lib/secrets/tailscale-authkey";`.

Enable **HTTPS certificates** in the tailnet's DNS settings (needed for
`tailscale serve --https` and for Web Push). The
`sprintmind-tailscale-serve` unit waits until Tailscale is up and then runs

```sh
tailscale serve --bg --https=443  http://127.0.0.1:7700
tailscale serve --bg --https=8443 http://127.0.0.1:7702
```

Check with `tailscale serve status`. After this, SSH over the tailnet
(`ssh root@remote-agent`) and set `services.openssh.openFirewall = false` to
close port 22 on the public interface.

## 6. Secrets

The OpenRouter key is a file outside the Nix store, read by systemd as a
credential (`LoadCredential`), so it stays root-only:

```sh
install -d -m 0700 /var/lib/secrets/remote-agent
install -m 0400 /dev/stdin /var/lib/secrets/remote-agent/openrouter-key # OpenRouter key (Pi runs), then Ctrl-D
systemctl restart sprintmind
systemctl status sprintmind
```

Set `openrouterKeyFile = null` if you do not use Pi on OpenRouter. Claude
accounts, ChatGPT accounts and GitHub tokens are added in the app
(Settings), not here.

### GitHub tokens

GitHub tokens live in the app ([ADR 0009](adr/0009-github-tokens-live-in-the-app.md)).
Add one fine-grained token per owner — one for your own repositories, one per
organization — in **Settings → GitHub tokens**: paste it, and it works at once,
from the phone, with no redeploy and no SSH. The app reads the token's owner,
repositories and expiry date from GitHub and refuses a token GitHub rejects.
Each project then uses the token that reaches its repository, chosen by the
repository's owner; **Add project** lists every repository of every token,
and **New project** creates a new repository under one of the tokens' owners
(see [the permission it needs](#token-permissions-and-repository-settings)).

- **Expiry.** About a week before a token expires, and again when GitHub
  starts rejecting one (revoked or expired), the app sends a push
  notification ("GitHub token problems" in Settings → Notifications) and
  marks the token "not working". Create a new token, add it, and remove the
  old one.
- **Repositories granted later** are picked up when **Add project** opens and
  by the daily check.
- **No token for an owner.** Its projects stay on the board; their runs and
  GitHub actions fail with "no GitHub token reaches <owner> — add one in
  Settings".
- **Redeploys.** Tokens are stored in the app's database in the data folder
  (`services.sprintmind.dataDir`), which auto-deploy and `nixos-rebuild` keep. A
  droplet rebuilt from a fresh image starts with an empty database: paste the
  tokens again.
- **The old `githubTokenFile`.** A deployment that still sets
  `services.sprintmind.githubTokenFile` keeps working: on start, the app
  imports that file's token into Settings (once). Once it shows up there, set
  the option to `null` (or remove it) and deploy, then delete the file. While
  the option is set, the service does not start without the file.

### Token permissions and repository settings

Agents never get a token. But CI on GitHub runs whatever code they push, so set up each repository so that CI cannot do what the app forbids, such as merging or pushing to the default branch.

Each fine-grained token has one resource owner (you or an organization) and should be limited to the repositories you add as projects. It needs these repository permissions:

- **Contents:** read and write (push ticket branches).
- **Pull requests:** read and write.
- **Issues:** read and write.
- **Commit statuses:** read.
- **Actions:** read (CI logs).
- **Checks:** read.
- **Metadata:** read.

Do **not** grant **Workflows**: without it, GitHub rejects any push that changes `.github/workflows`. The app also refuses agent pushes that touch `.github/`.

**New project** creates the repository with a token of the owner you pick, so that token also needs **Repository creation:** read and write. Add it only to the tokens you create projects with; the others stay as they are. It creates repositories under the token's owner and changes nothing else. In an organization, an owner must approve a token with this permission before it works. Without the permission, New project says which token lacks **Repository creation**, and nothing is created. New project does not use **Administration**, so it does not change the new repository's settings: it lists the ones below that are left to do, each with a link. A token limited to selected repositories may not reach a repository it created; New project then says so, with a link to the token on GitHub, and the project's tickets cannot start until you give the token access to it.

In each repository:

- **Settings → Actions → General → Workflow permissions:** choose **Read repository contents** (a read-only `GITHUB_TOKEN`), and leave "Allow GitHub Actions to create and approve pull requests" off.
- **Settings → Branches:** protect the default branch. Require a pull request, and do not let the Actions bot bypass the rule.

The Sprintmind repository itself also needs an Actions secret. The `update-flake-lock` job in `.github/workflows/daily.yml` opens a pull request when nixpkgs has an update, and the setting above stops the built-in `GITHUB_TOKEN` from doing that. Give the job its own token:

1. [Create a fine-grained token](https://github.com/settings/personal-access-tokens/new) limited to the Sprintmind repository, with **Contents:** read and write and **Pull requests:** read and write. Do not reuse a token from the app: those have more permissions than this job needs.
2. In the repository, open **Settings → Secrets and variables → Actions** and add the token as a repository secret named `FLAKE_LOCK_TOKEN`.

The app does not track this token, so it does not warn you before the token expires. Replace the secret's value with a new token before then; with an expired token, the job fails when it tries to open or update the pull request.

## 7. Sign in

The app creates a login token on first start. Print a one-tap pairing link:

```sh
ssh root@<droplet> 'echo "https://remote-agent.<tailnet>.ts.net/#/login?token=$(cat /var/lib/remote-agent/login-token)"'
```

Open it on your phone (or paste the token on the sign-in screen); the browser
stays signed in. Add the app to the home screen (needed for push
notifications on iOS). To sign every browser out, delete the `session_secret`
setting or replace the token file and restart the service.

## How updates flow

`services.sprintmind.autoDeploy` adds the `sprintmind-auto-deploy` timer
(every `interval`, default 10 min). Each run:

1. resolves the flake's latest revision (`nix flake metadata --json --refresh`)
   and compares it with the running system's `configurationRevision`
   (`nixos-version --configuration-revision`; the flake sets it from
   `self.rev`). Equal → nothing to do. A revision that failed before is skipped.
2. `POST /api/drain {"drain":true}` so no new agent runs start, then polls
   `GET /api/idle` every 30 s until it is `{"idle":true}`. After
   `maxWaitHours` (default 6) it undrains and tries again next time.
3. `nixos-rebuild switch --flake <locked url>#droplet` — the exact revision
   resolved in step 1.
4. `sprintmind healthcheck` up to `healthRetries` times (6 s apart). On
   failure: `nixos-rebuild switch --rollback`, the revision is remembered as
   failed, and the app is checked again. Once the rollback succeeded, the
   failed version is deleted, so it never takes one of the places below.
5. `POST /api/drain {"drain":false}`.
6. Keeps the running app version and the `keepVersions` (default 3) before
   it, so the droplet can always roll back that far, and deletes the older
   ones (`nix-env --delete-generations +<keepVersions + 1>`, `+4` by
   default) after a healthy deploy, when the check found nothing new, when it
   skipped a failed revision, and when the build failed before anything was
   switched. How old a version is never matters. When a version was deleted, `nix-store --gc`
   removes the store files nothing uses any more. A failure here is only
   logged. The weekly `nix.gc` of the example host deletes no versions; it
   only collects unused store files.

So: merge to `main` → the droplet deploys within one interval after the
running agents finish, rolls back by itself if the new version is
unhealthy, and keeps only the last few versions on the disk.

```sh
journalctl -u sprintmind-auto-deploy       # what it did and why
systemctl start sprintmind-auto-deploy     # deploy now
rm /var/lib/sprintmind-deploy/failed-rev   # retry a revision that failed
nix-env -p /nix/var/nix/profiles/system --list-generations  # the app versions kept
```

## Updating hashes after dependency changes

`nix/package.nix` holds `vendorHash` (Go modules) and `npmDepsHash`
(`web/package-lock.json`). After changing dependencies, set the hash to
`lib.fakeHash`, run `nix build .#sprintmind 2>&1 | grep got:` and paste the
`got:` value back.
