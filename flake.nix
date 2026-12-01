{
  description = "Sync server keeping e-reader reading state in step with Readeck";

  inputs.nixpkgs.url = "nixpkgs/nixos-26.05";

  outputs =
    { self, nixpkgs }:
    let
      supportedSystems = [
        "x86_64-linux"
        "x86_64-darwin"
        "aarch64-linux"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs supportedSystems;
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        rec {
          # go.mod requires Go 1.27.
          reader-hub = (pkgs.buildGoModule.override { go = pkgs.go_1_27; }) {
            pname = "reader-hub";
            version = "latest";
            src = ./.;
            vendorHash = "sha256-Zs6IKC/OK/QkjVj125YXspp5BVbTzFy8uJbf9vkolC0=";
            subPackages = [ "cmd/reader-hub" ];
          };
          default = reader-hub;
        }
      );
    };
}
