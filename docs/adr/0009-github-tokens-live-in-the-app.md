# GitHub tokens live in the app, not in sops or deploy files

GitHub tokens, one fine-grained token per owner, are pasted in Settings and stored in the app's database on the droplet, the same way Claude accounts are, and each project uses the token that reaches its owner. Adding an organization must be a 30-second job from the phone, with no commit, redeploy or SSH. The cost is that the tokens are not declarative or backed up: auto-deploy and `nixos-rebuild` keep them, but a droplet rebuilt from a fresh image needs them pasted again. The old `githubTokenFile` is still read so existing deployments keep working.

## Considered Options

- sops-encrypted file committed to the repo. Rejected: every new or rotated token needs a computer with sops and the key plus a commit and a deploy, the droplet needs its own age key that a rebuild from a fresh image replaces, and the encrypted tokens would sit in a public repo.
- More plain files on the droplet, one per token. Rejected: every new organization needs SSH and a restart.
