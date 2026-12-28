# heic2jpg

A tiny Windows tool that batch-converts HEIC/HEIF photos (e.g. from an iPhone) to JPEG.

- **No installation, no dependencies.** A single `.exe`. The HEIC decoder is built in, so you don't need Microsoft's HEIF/HEVC extensions or anything else.
- **Drag and drop.** Drop photos or whole folders onto `heic2jpg.exe`.
- **Keeps metadata.** EXIF data (capture date, GPS location, camera info) and the colour profile (Display P3 on iPhones) are copied to the JPEG.
- **Correct rotation.** Photos come out upright.
- **Safe.** The originals are never touched, and an existing JPEG is never overwritten, so you can run it again on the same folder.

## Download

Get `heic2jpg.exe` from the [latest release](https://github.com/kiimpan/heic2jpg/releases/latest).

The first time you run it, Windows SmartScreen may say *"Windows protected your PC"*, because the exe is not code-signed. Click **More info** → **Run anyway**.

## Usage

**Option 1:** drag and drop one or more `.heic` files, or a folder, onto `heic2jpg.exe`.

**Option 2:** put `heic2jpg.exe` in the folder with your photos and double-click it. Every HEIC photo in that folder and its subfolders is converted.

Each JPEG is saved next to its original with the same name, so `IMG_1234.HEIC` becomes `IMG_1234.jpg`. It uses JPEG quality 92, and the JPEG gets the same modification date as the original.

> The program's console messages are in English.

## Building from source

Requires [Go](https://go.dev/dl/) 1.27.5 or newer. No C compiler is needed.

```sh
go build -tags nodynamic -trimpath -ldflags "-s -w" -o heic2jpg.exe .
```

The `nodynamic` tag makes the program always use the embedded decoder, even if a `libheif` DLL happens to be installed on the machine.

To cross-compile from Linux or macOS, set `GOOS=windows GOARCH=amd64`.

Pushing a tag like `v1.2.3` makes GitHub Actions build the exe and publish it as a release.

## License

heic2jpg is licensed under the [GNU Affero General Public License v3.0](LICENSE).

It is AGPL because it bundles the [`heic`](https://github.com/imazen/heic) decoder by Imazen, which is licensed under AGPL-3.0.

### Third-party components

| Component | License |
|---|---|
| [gen2brain/heic](https://github.com/gen2brain/heic) (Go bindings) | MIT |
| [imazen/heic](https://github.com/imazen/heic) (HEIC decoder, embedded as WebAssembly) | AGPL-3.0 |
| [tetratelabs/wazero](https://github.com/tetratelabs/wazero) (WebAssembly runtime) | Apache-2.0 |
| [ebitengine/purego](https://github.com/ebitengine/purego) | Apache-2.0 |
| [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) | BSD-3-Clause |
