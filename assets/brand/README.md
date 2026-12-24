# Kami App icons

The icon is the Kami bot, in its resting pose, on **#FFFFFF**. `kami.svg` is the
editable transparent symbol, the same drawing the website uses. `kami.png` is its
matching 2048px raster master. The shared exporter uses the committed master, so
client builds need no SVG renderer.

From the repository root, with Python 3 and Pillow installed:

```sh
python3 scripts/build-app-icons.py
```

This exports every format to `assets/app-icons/`, then copies them into the
mobile App icon, desktop package icons, Web App icons and both browser favicons.
The desktop `build-icons.py` entry point delegates to this exporter.

It writes:

- An opaque 1024px square PNG for iOS and legacy Android, with no baked corners.
- 512px, 192px and 64px white-background PNGs and a multi-size favicon ICO.
- A rounded desktop tile PNG, ICNS and multi-size Windows ICO.
- An Android transparent foreground inside the central 66/108 safe circle,
  plus an alpha-only monochrome mask with the white of the eye cut out. Expo
  supplies the white background.
- An editable square white-background App icon SVG and transparent SVG symbol.
- A white rounded PNG tile with a subtle edge for README headings (`readme-icon.png`).

Android's launcher applies its own mask, and iOS also masks the full square.
See the [Expo icon configuration](https://docs.expo.dev/develop/user-interface/splash-screen-and-app-icon/)
and [Android adaptive icon guide](https://developer.android.com/develop/ui/compose/system/icon_design_adaptive).

If editing the drawing, rerender the SVG at 2048×2048 with transparency into
`kami.png` before running the exporter:

```sh
rsvg-convert -w 2048 -h 2048 assets/brand/kami.svg -o assets/brand/kami.png
```

In-app companion illustrations are separate assets and are not consumed by this
exporter.

Client builds consume the exported files directly. Mobile native projects must be regenerated
with Expo Prebuild and rebuilt for an installed App's launcher icon to change;
updating JavaScript alone cannot replace an installed native icon.
