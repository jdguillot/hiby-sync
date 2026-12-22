{
  description = "hiby-sync: sync a Pinchflat playlist folder to a HiBy R1";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      version = "0.1.0";
    in
    {
      packages = forAll (pkgs: {
        # GUI (hiby-sync) + CLI (hiby-sync-cli). A Wails production build is
        # just `go build -tags desktop,production`, so the wails CLI isn't needed.
        default = pkgs.buildGoModule {
          pname = "hiby-sync";
          inherit version;
          src = self;
          vendorHash = "sha256-HmHskiLfYQwVm7HTWWb829CTd9LAj/fjTV+aEd5HyKY=";
          subPackages = [ "." "cmd/hiby-sync-cli" ];
          tags = [ "desktop" "production" "webkit2_41" ];
          ldflags = [ "-s" "-w" "-X main.version=${version}" ];

          nativeBuildInputs = with pkgs; [ pkg-config wrapGAppsHook3 copyDesktopItems ];
          buildInputs = with pkgs; [ gtk3 webkitgtk_4_1 ];

          desktopItems = [
            (pkgs.makeDesktopItem {
              name = "hiby-sync";
              desktopName = "Music Sync";
              comment = "Copy your playlist to your HiBy";
              exec = "hiby-sync";
              icon = "hiby-sync";
              categories = [ "AudioVideo" "Audio" ];
            })
          ];

          postInstall = ''
            install -Dm644 build/appicon.png $out/share/icons/hicolor/512x512/apps/hiby-sync.png
          '';

          meta.mainProgram = "hiby-sync";
        };
      });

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
