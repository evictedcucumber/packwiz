{
  inputs.my-nixpkgs.url = "github:evictedcucumber/nixpkgs";
  inputs.nixpkgs.follows = "my-nixpkgs/nixpkgs";

  outputs = {
    self,
    my-nixpkgs,
    nixpkgs,
  }:
    with nixpkgs.lib; let
      explicitlyUnsupportedSystems = [
        # Go has no bootstrap binary for FreeBSD in nixpkgs, so buildGoModule
        # can't evaluate on this system.
        "x86_64-freebsd"
      ];

      # All nix-supported systems except explicitlyUnsupportedSystems
      supportedSystems =
        filter
        (s: ! elem s explicitlyUnsupportedSystems)
        nixpkgs.lib.systems.flakeExposed;

      forAllSystems = genAttrs supportedSystems;

      nixpkgsFor = forAllSystems (system:
        import nixpkgs {
          inherit system;
          overlays = [my-nixpkgs.overlays.default];
        });
    in {
      packages = forAllSystems (system: let
        pkgs = nixpkgsFor.${system};
      in rec {
        packwiz = pkgs.callPackage ./nix {
          version = substring 0 8 self.rev or "dirty";
          # Bump this whenever go.mod/go.sum change: clear the file, run
          # `nix build`, and copy the "got:" hash from the failed build
          # back into nix/vendor-hash.
          vendorHash = fileContents ./nix/vendor-hash;
        };
        default = packwiz;
      });

      devShells = forAllSystems (system: let
        pkgs = nixpkgsFor.${system};
      in {
        default = pkgs.mkShell {
          inputsFrom = [self.packages.${system}.packwiz];
          packages = [pkgs.gopls];
        };
      });

      formatter = forAllSystems (system: nixpkgsFor.${system}.alejandra);
    };
}
