# Example host: a 2 GB DigitalOcean droplet running Sprintmind, reachable
# only over Tailscale. Build its image with `nix build .#do-image`; see
# docs/deploy.md.
#
# It was set up when the app was still called remote-agent. Its host name, data
# folder and secrets folder keep that name on purpose (docs/adr/0020-*.md); a
# new server changes them before its first start (docs/deploy.md).
{
  config,
  lib,
  modulesPath,
  ...
}:
{
  imports = [
    # Pulls in virtualisation/digital-ocean-config.nix (disk, grub, metadata,
    # SSH keys from the droplet's metadata) and defines
    # system.build.digitalOceanImage.
    "${modulesPath}/virtualisation/digital-ocean-image.nix"
  ];

  options.droplet.sshKeys = lib.mkOption {
    type = lib.types.listOf lib.types.str;
    default = [ ];
    example = [ "ssh-ed25519 AAAA... you@laptop" ];
    description = ''
      Extra SSH public keys for root. Keys chosen when creating the droplet
      are fetched from DigitalOcean's metadata as well.
    '';
  };

  config = {
    system.stateVersion = "26.11";
    # The old name on purpose (ADR 0020): Tailscale makes the web address from
    # it, and to every device a new address is a different app.
    networking.hostName = "remote-agent";

    droplet.sshKeys = [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGuG2s0tXyY7L8ncB5ojbbONVZE5+VtULm9yl8Ro0J5D s1n7ax@s1n7ax"
    ];

    nixpkgs.config.allowUnfreePredicate = pkg: lib.getName pkg == "claude-code";

    services.sprintmind = {
      enable = true;
      # The old name on purpose (ADR 0020): the server's data is in this folder,
      # and nothing moves it.
      dataDir = "/var/lib/remote-agent";
      maxParallelRuns = 3;
      # Put the secrets here after first boot (see docs/deploy.md). The folder
      # has the old name on purpose (ADR 0020): it was filled by hand, and the
      # app does not start when a file named here is missing.
      # GitHub tokens are added in the app; this old token file is imported
      # once. Set it to null once the token shows up in Settings.
      githubTokenFile = "/var/lib/secrets/remote-agent/github-token";
      openrouterKeyFile = "/var/lib/secrets/remote-agent/openrouter-key";
      # publicURL = "https://remote-agent.<tailnet>.ts.net";
      # previewURL = "https://remote-agent.<tailnet>.ts.net:8443";
      tailscale.enable = true;
      # Unattended `tailscale up`; leave null to run `tailscale up` by hand.
      # tailscale.authKeyFile = "/var/lib/secrets/tailscale-authkey";
      autoDeploy = {
        enable = true;
        flake = "github:s1n7ax/sprintmind#droplet";
        interval = "10min";
      };
    };

    # The ids of the app's user from before the rename, when its name was
    # remote-agent. With them, the user's files keep their owner (ADR 0020).
    users.users.sprintmind.uid = 997;
    users.groups.sprintmind.gid = 997;

    # Only the deploy that brings the new name needs this: it still runs in the
    # old unit when the new unit's timer fires for the first time.
    systemd.services.sprintmind-auto-deploy.after = [ "remote-agent-auto-deploy.service" ];

    # 2 GB RAM: compressed swap absorbs agent peaks and nixos-rebuild builds.
    zramSwap = {
      enable = true;
      memoryPercent = 100;
      algorithm = "zstd";
    };

    # Key-only SSH. Port 22 stays open publicly so the droplet can be reached
    # before Tailscale is up; once it is, set openFirewall = false and use
    # SSH over the tailnet.
    services.openssh = {
      enable = true;
      openFirewall = lib.mkDefault true;
      settings = {
        PasswordAuthentication = false;
        KbdInteractiveAuthentication = false;
        PermitRootLogin = "prohibit-password";
      };
    };
    users.users.root.openssh.authorizedKeys.keys = config.droplet.sshKeys;

    nix.settings = {
      experimental-features = [
        "nix-command"
        "flakes"
      ];
      # Keep builds on a 2 GB box from fanning out.
      max-jobs = 1;
      cores = 1;
    };
    # Old app versions are deleted by count, never by age: auto-deploy keeps
    # the running one and the 3 before it. The weekly collection removes only
    # store files nothing uses.
    nix.gc = {
      automatic = true;
      dates = "weekly";
    };
    boot.loader.grub.configurationLimit = 10;
  };
}
