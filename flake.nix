{
  description = "remote-agent: a self-hosted, mobile-first board where coding agents work tickets 24/7";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    # Temporary: a nixpkgs master commit whose Claude Code (2.1.354, the
    # first with Opus 5.6) is newer than nixos-unstable's. Only its
    # claude-code manifest is read (nix/module.nix); pinned by rev so the
    # daily lock update cannot move it. Remove once the channel catches up.
    nixpkgs-claude = {
      url = "github:NixOS/nixpkgs/46e76fca58a96583d4a8b513a3a22c7f0c7dbe26";
      flake = false;
    };
  };

  outputs =
    { self, nixpkgs, ... }:
    let
      inherit (nixpkgs) lib;
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      pkgsFor =
        system:
        import nixpkgs {
          inherit system;
          # claude-code is unfree; nothing else is allowed.
          config.allowUnfreePredicate = pkg: lib.getName pkg == "claude-code";
        };
      forAll = f: lib.genAttrs systems (system: f (pkgsFor system));

      # TEMPORARY: Go 1.27.5 fixes standard library vulnerabilities that our
      # code reaches (GO-2026-6859, -7037, -7038, -7039, -7049, -7051, -7052),
      # and the pinned nixpkgs only ships Go 1.27.3. Remove this override, and
      # use pkgs.go and pkgs.buildGoModule again, once nixpkgs' go_1_27 is
      # 1.27.5 or newer. Used by the dev shell and the remote-agent package
      # (so also by the go check and the droplet).
      goFor =
        pkgs:
        pkgs.go_1_27.overrideAttrs (
          finalAttrs: old: {
            version = "1.27.5";
            src = pkgs.fetchurl {
              url = "https://go.dev/dl/go${finalAttrs.version}.src.tar.gz";
              hash = "sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=";
            };
          }
        );

      baseVersion =
        if builtins.pathExists ./VERSION then lib.trim (builtins.readFile ./VERSION) else "0.0.0";
      version = "${baseVersion}+${self.shortRev or self.dirtyShortRev or "dirty"}";
    in
    {
      packages = forAll (
        pkgs:
        rec {
          remote-agent = pkgs.callPackage ./nix/package.nix {
            inherit version;
            buildGoModule = pkgs.buildGoModule.override { go = goFor pkgs; };
          };
          default = remote-agent;
        }
        // lib.optionalAttrs (pkgs.stdenv.hostPlatform.system == "x86_64-linux") {
          # DigitalOcean custom image (qcow2.gz) of the example droplet host.
          do-image = self.nixosConfigurations.droplet.config.system.build.digitalOceanImage;
        }
      );

      nixosModules.default = import ./nix/module.nix self;

      nixosConfigurations.droplet = lib.nixosSystem {
        modules = [
          self.nixosModules.default
          ./nix/hosts/droplet.nix
          {
            nixpkgs.hostPlatform = "x86_64-linux";
            # Compared with the flake's latest revision by auto-deploy.
            system.configurationRevision = self.rev or self.dirtyRev or null;
          }
        ];
      };

      checks = forAll (
        pkgs:
        let
          remote-agent = self.packages.${pkgs.stdenv.hostPlatform.system}.remote-agent;
        in
        {
          inherit remote-agent;
          vm = import ./nix/tests/vm.nix { inherit self pkgs; };

          # go vet + go test with the same sources and modules as the package.
          go = remote-agent.overrideAttrs (old: {
            pname = "remote-agent-go-check";
            doCheck = true;
            # The skills and orchestrator tests drive real git repositories.
            nativeBuildInputs = (old.nativeBuildInputs or [ ]) ++ [ pkgs.git ];
            checkPhase = ''
              runHook preCheck
              export HOME=$TMPDIR
              git config --global user.name check
              git config --global user.email check@example.invalid
              go vet ./...
              go test ./...
              runHook postCheck
            '';
            installPhase = "touch $out";
            postInstall = "";
          });

          nixfmt = pkgs.runCommand "nixfmt-check" { nativeBuildInputs = [ pkgs.nixfmt ]; } ''
            cd ${self}
            find . -name '*.nix' -print0 | xargs -0 nixfmt --check
            touch $out
          '';
        }
      );

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            (goFor pkgs)
            gopls
            golangci-lint
            govulncheck
            nodejs
            sqlite
            bubblewrap
            git
            playwright-driver.browsers
            nixfmt
            actionlint
            shellcheck
          ];
          PLAYWRIGHT_BROWSERS_PATH = "${pkgs.playwright-driver.browsers}";
          PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS = "true";
        };
      });

      formatter = forAll (pkgs: pkgs.nixfmt-tree);
    };
}
