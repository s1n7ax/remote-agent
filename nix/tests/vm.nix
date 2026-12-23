# NixOS VM test: the module on a 2 GB machine, bound to loopback only, small
# idle RSS, bubblewrap usable by the service user (also under the unit's own
# hardening), and auto-deploy: the rollback path and keeping only the last
# app versions.
{ self, pkgs }:
let
  inherit (pkgs) lib;

  # The test server is like the live one (nix/hosts/droplet.nix): it was set up
  # before the app's rename, so its data folder has the old name (ADR 0020) and
  # the ids of the app's user are fixed.
  dataDir = "/var/lib/remote-agent";
  id = 997;

  # Fakes for the auto-deploy script: they simulate a deploy without a real
  # flake or nixos-rebuild. App versions are real generations of a profile
  # next to the system one, made and deleted by the real nix-env, and the
  # Nix store clean-up is the real one.
  fakeProfile = "/nix/var/nix/profiles/fake-system";
  fakeNix = pkgs.writeShellScript "fake-nix" ''
    # nix flake metadata --json --refresh <ref>
    echo "{\"revision\":\"$(cat /tmp/fake-rev)\",\"url\":\"path:/fake?rev=$(cat /tmp/fake-rev)\"}"
  '';
  fakeNixosVersion = pkgs.writeShellScript "fake-nixos-version" "echo old-rev";
  # new-version <name>: a new app version, a store path of its own made the
  # profile's next generation, as nixos-rebuild switch does. Its store path
  # is kept in /tmp/fake-versions/<name>.path.
  newVersion = pkgs.writeShellScript "new-version" ''
    set -eu
    mkdir -p /tmp/fake-versions
    echo "$1" > "/tmp/fake-versions/$1"
    path=$(nix-store --add "/tmp/fake-versions/$1")
    echo "$path" > "/tmp/fake-versions/$1.path"
    nix-env --profile ${fakeProfile} --set "$path"
  '';
  fakeNixosRebuild = pkgs.writeShellScript "fake-nixos-rebuild" ''
    set -eu
    echo "fake-nixos-rebuild $*" >> /tmp/fake-rebuild.log
    if [ "$2" = --rollback ]; then
      nix-env --profile ${fakeProfile} --rollback
      systemctl start sprintmind.service
      touch /tmp/rolled-back
    else
      if [ -e /tmp/fail-build ]; then
        # The build fails: nothing is switched.
        exit 1
      fi
      ${newVersion} "$(cat /tmp/fake-rev)"
      if [ -e /tmp/break-deploy ]; then
        # The new version does not come up.
        systemctl stop sprintmind.service
      fi
    fi
  '';
  # The real nix-store, with each call logged.
  loggedNixStore = pkgs.writeShellScript "logged-nix-store" ''
    echo "nix-store $*" >> /tmp/nix-store.log
    exec nix-store "$@"
  '';
in
pkgs.testers.runNixOSTest {
  name = "sprintmind";

  nodes.server =
    { config, ... }:
    {
      imports = [ self.nixosModules.default ];
      virtualisation.memorySize = 2048;
      virtualisation.cores = 2;

      services.sprintmind = {
        enable = true;
        inherit dataDir;
        githubTokenFile = "${pkgs.writeText "github-token" "test-token"}";
        tailscale.serve = false;
        autoDeploy = {
          enable = true;
          flake = "path:/fake#server";
        };
      };
      users.users.sprintmind.uid = id;
      users.groups.sprintmind.gid = id;
      # Only the test drives the timer.
      systemd.timers.sprintmind-auto-deploy.enable = false;

      # Same sandboxing as the app, running bwrap the way the app will.
      systemd.services.bwrap-probe = {
        path = [ config.services.sprintmind.bubblewrapPackage ];
        serviceConfig =
          lib.filterAttrs (
            n: _:
            !lib.elem n [
              "ExecStart"
              "ExecStartPre"
              "Restart"
              "RestartSec"
              "LoadCredential"
            ]
          ) config.systemd.services.sprintmind.serviceConfig
          // {
            Type = "oneshot";
            ExecStart = pkgs.writeShellScript "bwrap-probe" ''
              set -eux
              env=$(${pkgs.jq}/bin/jq -r .sandboxEnv ${dataDir}/config.json)
              mkdir -p ${dataDir}/probe
              bwrap --unshare-all --share-net --die-with-parent \
                --ro-bind /nix/store /nix/store \
                --bind ${dataDir}/probe /work --chdir /work \
                --proc /proc --dev /dev --tmpfs /tmp \
                --setenv PATH "$env/bin" --setenv HOME /work \
                "$env/bin/bash" -c 'git --version && echo hello > /work/out && id -u'
              test "$(cat ${dataDir}/probe/out)" = hello
              # Chromium (as used by playwright-mcp) inside the sandbox.
              chrome=$(echo ${pkgs.playwright-driver.browsers}/chromium-*/chrome-linux*/chrome)
              bwrap --unshare-all --die-with-parent \
                --ro-bind /nix/store /nix/store \
                --bind ${dataDir}/probe /work --chdir /work \
                --proc /proc --dev /dev --tmpfs /tmp --tmpfs /dev/shm \
                --setenv HOME /work \
                "$chrome" --headless --disable-gpu --dump-dom \
                  'data:text/html,<p id=x>sandboxed-chromium-ok</p>' > ${dataDir}/probe/dom
              grep -q sandboxed-chromium-ok ${dataDir}/probe/dom
            '';
          };
      };

      environment.systemPackages = [
        pkgs.jq
        pkgs.bubblewrap
      ];
      environment.etc = {
        "fake/nix".source = fakeNix;
        "fake/nixos-version".source = fakeNixosVersion;
        "fake/nixos-rebuild".source = fakeNixosRebuild;
        "fake/new-version".source = newVersion;
        "fake/nix-store".source = loggedNixStore;
      };
    };

  nodes.client = {
    environment.systemPackages = [ pkgs.curl ];
  };

  testScript =
    { nodes, ... }:
    let
      deploy = lib.getExe nodes.server.services.sprintmind.autoDeploy.package;
      bwrap = lib.getExe pkgs.bubblewrap;
      env = lib.concatStringsSep " " [
        "RA_FLAKE=path:/fake#server"
        "RA_NIX=/etc/fake/nix"
        "RA_NIXOS_VERSION=/etc/fake/nixos-version"
        "RA_NIXOS_REBUILD=/etc/fake/nixos-rebuild"
        "RA_NIX_STORE=/etc/fake/nix-store"
        "RA_SYSTEM_PROFILE=${fakeProfile}"
        "RA_STATE_DIR=/tmp/deploy-state"
        # As the module sets it: a wrong path would stop every deploy.
        "RA_TOKEN_FILE=${nodes.server.systemd.services.sprintmind-auto-deploy.environment.RA_TOKEN_FILE}"
        "RA_HEALTH_RETRIES=5"
        "RA_HEALTH_DELAY=1"
        "RA_POLL_SECS=1"
      ];
    in
    ''
      start_all()

      with subtest("service is active and healthy on loopback"):
          server.wait_for_unit("sprintmind.service")
          server.wait_for_open_port(7700)
          code = server.succeed("curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:7700/healthz")
          assert code == "200", f"/healthz returned {code}"
          server.succeed("sprintmind healthcheck --url http://127.0.0.1:7700")
          listeners = server.succeed("ss -ltnH '( sport = :7700 or sport = :7701 )' | awk '{print $4}'").split()
          print("listeners:", listeners)
          assert listeners and all(l.startswith("127.0.0.1:") for l in listeners), listeners

      with subtest("the app uses the data folder it is given, under the user's fixed ids"):
          owner = server.succeed("stat -c '%U %u:%g' ${dataDir} ${dataDir}/remote-agent.db").splitlines()
          assert owner == ["sprintmind ${toString id}:${toString id}"] * 2, owner
          server.succeed("test ! -e /var/lib/sprintmind")

      with subtest("the API needs the login token"):
          code = server.succeed("curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:7700/api/state")
          assert code == "401", f"/api/state without credentials returned {code}"
          server.succeed("test \"$(stat -c %a ${dataDir}/login-token)\" = 600")
          server.succeed("curl -fsS -H \"Authorization: Bearer $(cat ${dataDir}/login-token)\" http://127.0.0.1:7700/api/state | jq -e 'has(\"projects\")'")

      with subtest("the state carries the server's memory and disk use"):
          server.succeed("curl -fsS -H \"Authorization: Bearer $(cat ${dataDir}/login-token)\" http://127.0.0.1:7700/api/state | jq -e '(.system.ram | type == \"number\") and .system.diskTotal > 0 and .system.diskUsed <= .system.diskTotal'")

      with subtest("config.json follows the Config contract"):
          server.succeed("jq -e '.listen == \"127.0.0.1:7700\" and .mcpListen == \"127.0.0.1:7701\" and .maxParallelRuns == 5' ${dataDir}/config.json")
          server.succeed("jq -e '.githubTokenFile == \"/run/credentials/sprintmind.service/github-token\"' ${dataDir}/config.json")
          server.succeed("test -x \"$(jq -r .mcpServers.playwright.command ${dataDir}/config.json)\"")
          server.succeed("test -x \"$(jq -r .claudeBin ${dataDir}/config.json)\"")
          server.succeed("test -x \"$(jq -r .piBin ${dataDir}/config.json)\"")
          server.succeed("test -x \"$(jq -r .sandboxEnv ${dataDir}/config.json)/bin/git\"")
          server.succeed("systemctl show -p Slice --value sprintmind.service | grep -qx sprintmind.slice")
          server.succeed("systemctl show -p MemoryHigh --value sprintmind.slice | grep -qx 1610612736")

      with subtest("the app is not reachable from another machine"):
          client.wait_for_unit("multi-user.target")
          client.succeed("ping -c1 -W5 server")
          for port in (7700, 7701, 7702):
              client.fail(f"curl -sS --max-time 5 http://server:{port}/healthz")

      with subtest("idle RSS is under 150 MB"):
          pid = server.succeed("systemctl show -p MainPID --value sprintmind.service").strip()
          rss_kb = int(server.succeed(f"awk '/^VmRSS/ {{print $2}}' /proc/{pid}/status").strip())
          print(f"sprintmind idle VmRSS: {rss_kb} kB ({rss_kb / 1024:.1f} MB)")
          assert rss_kb < 150 * 1024, f"idle RSS {rss_kb} kB >= 150 MB"

      with subtest("bubblewrap works for the service user"):
          server.succeed("sudo -u sprintmind ${bwrap} --unshare-all --ro-bind /nix/store /nix/store --proc /proc --dev /dev ${pkgs.coreutils}/bin/true")
          server.succeed("systemctl start bwrap-probe.service")
          print(server.succeed("journalctl -u bwrap-probe.service --no-pager | tail -n 5"))

      def versions():
          """The app versions, oldest first: name -> store path."""
          out = server.succeed("for l in $(ls -v ${fakeProfile}-*-link); do readlink $l; done").split()
          return {p.split("-", 1)[1]: p for p in out}

      def running():
          return server.succeed("readlink -f ${fakeProfile}").strip().split("-", 1)[1]

      def new_versions(*names):
          for name in names:
              server.succeed(f"/etc/fake/new-version {name}")

      with subtest("auto-deploy: up to date with no version to delete"):
          server.succeed("echo old-rev > /tmp/fake-rev")
          new_versions("v1", "v2", "v3")
          out = server.succeed("${env} ${deploy} 2>&1")
          print(out)
          assert "up to date" in out
          assert list(versions()) == ["v1", "v2", "v3"], versions()
          # Nothing deleted: no Nix store clean-up.
          server.succeed("test ! -e /tmp/nix-store.log")

      with subtest("auto-deploy: up to date deletes the versions before the last 3"):
          new_versions("v4", "v5", "v6")
          before = versions()
          out = server.succeed("${env} ${deploy} 2>&1")
          print(out)
          assert "up to date" in out and "deleted 2 app version(s)" in out
          assert list(versions()) == ["v3", "v4", "v5", "v6"], versions()
          assert running() == "v6"
          server.succeed("grep -qx 'nix-store --gc' /tmp/nix-store.log")
          for name in ("v1", "v2"):
              server.succeed(f"test ! -e {before[name]}")
          for name in ("v3", "v4", "v5", "v6"):
              server.succeed(f"test -e {before[name]}")

      with subtest("auto-deploy: failing health check rolls back and deletes the failed version"):
          server.succeed("rm /tmp/nix-store.log")
          before = versions()
          server.succeed("echo bad-rev > /tmp/fake-rev; touch /tmp/break-deploy")
          out = server.fail("${env} ${deploy} 2>&1")
          print(out)
          assert "draining" in out and "app is idle" in out
          assert "rolling back" in out and "rolled back to the previous generation" in out
          assert "app healthy after rollback" in out
          assert "deleting the failed version" in out
          server.succeed("test -e /tmp/rolled-back")
          server.succeed("grep -x 'fake-nixos-rebuild switch --rollback' /tmp/fake-rebuild.log")
          # The failed version is gone, its store files too; the versions
          # before it are untouched.
          assert versions() == before, versions()
          assert running() == "v6"
          server.succeed("grep -qx 'nix-store --gc' /tmp/nix-store.log")
          server.succeed("test ! -e \"$(cat /tmp/fake-versions/bad-rev.path)\"")
          server.wait_for_unit("sprintmind.service")
          server.succeed("curl -fsS http://127.0.0.1:7700/api/idle | jq -e '.draining == false'")
          # The failed revision is not retried, and with no version to
          # delete there is no Nix store clean-up.
          server.succeed("rm /tmp/nix-store.log")
          out = server.succeed("${env} ${deploy} 2>&1")
          print(out)
          assert "skipping bad-rev" in out
          assert versions() == before, versions()
          server.succeed("test ! -e /tmp/nix-store.log")

      with subtest("auto-deploy: a failed build switches nothing and deletes the versions before the last 3"):
          new_versions("v7", "v8")
          before = versions()
          server.succeed("rm /tmp/break-deploy /tmp/rolled-back; touch /tmp/fail-build; echo new-rev > /tmp/fake-rev")
          out = server.fail("${env} ${deploy} 2>&1")
          print(out)
          assert "before activation" in out and "undrained" in out
          assert list(versions()) == ["v5", "v6", "v7", "v8"], versions()
          assert running() == "v8"
          server.succeed("grep -qx 'nix-store --gc' /tmp/nix-store.log")
          for name in ("v3", "v4"):
              server.succeed(f"test ! -e {before[name]}")
          server.succeed("rm /tmp/fail-build /tmp/nix-store.log")

      with subtest("auto-deploy: healthy deploy keeps the new version and the 3 before it, and undrains"):
          new_versions("v9", "v10")
          before = versions()
          assert list(before) == ["v5", "v6", "v7", "v8", "v9", "v10"], before
          server.succeed("echo good-rev > /tmp/fake-rev")
          out = server.succeed("${env} ${deploy} 2>&1")
          print(out)
          assert "deployed good-rev" in out and "undrained" in out
          server.succeed("grep -q 'switch --flake path:/fake?rev=good-rev#server' /tmp/fake-rebuild.log")
          assert list(versions()) == ["v8", "v9", "v10", "good-rev"], versions()
          assert running() == "good-rev"
          server.succeed("grep -qx 'nix-store --gc' /tmp/nix-store.log")
          for name in ("v5", "v6", "v7"):
              server.succeed(f"test ! -e {before[name]}")
          for name in ("v8", "v9", "v10"):
              server.succeed(f"test -e {before[name]}")
          server.succeed("test ! -e /tmp/rolled-back")
          server.succeed("curl -fsS http://127.0.0.1:7700/api/idle | jq -e '.draining == false'")

      with subtest("auto-deploy unit is wired"):
          server.succeed("systemctl cat sprintmind-auto-deploy.service | grep -q RA_FLAKE=path:/fake#server")
          server.succeed("systemctl cat sprintmind-auto-deploy.service | grep -q RA_KEEP_VERSIONS=3")
    '';
}
