{
  description = "hiby-sync: sync a Pinchflat playlist folder to a HiBy R1";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            gopls
            wails
            pkg-config
            gtk3
            webkitgtk_4_1
            nsis # optional: Windows installer via `wails build -nsis`
          ];
        };
      });
    };
}
