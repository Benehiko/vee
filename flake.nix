{
  description = "Tools for building vee";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-26.11";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages.aarch64-darwin = import ./nix/packages.nix nixpkgs.legacyPackages.aarch64-darwin;

      devShells = forAllSystems (
        pkgs:
        let
          inherit (pkgs.stdenv.hostPlatform) isDarwin;
          shell = if isDarwin then pkgs.mkShellNoCC else pkgs.mkShell;
          appleCompiler = pkgs.lib.optionalAttrs isDarwin {
            CC = "/usr/bin/cc";
            CXX = "/usr/bin/c++";
          };
          native = [
            pkgs.meson
            pkgs.ninja
            pkgs.pkg-config
            pkgs.python3
            pkgs.python3Packages.pyyaml
          ];
        in
        {
          default = shell {
            packages = native ++ [
              pkgs.gnumake
              pkgs.go_1_27
              pkgs.golangci-lint
              pkgs.shellcheck
            ];

            env = appleCompiler // {
              GOTOOLCHAIN = "local";
            };
          };

          native = shell {
            packages = native;
            env = appleCompiler;
          };
        }
      );
    };
}
