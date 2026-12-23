# Kami App icons

The selected color is sunny blue **#347AE5** on **#FFFFFF**. Both approved
geometries remain available: `egg` (currently installed) and `capsule`.

`egg.svg` and `capsule.svg` are editable transparent symbols. Their matching
2048px PNGs are the raster masters. The holes are transparent. The shared
exporter uses those committed masters, so client builds need no SVG renderer.

From the repository root, with Python 3 and Pillow installed:

```sh
python3 scripts/build-app-icons.py --variant egg
```

This exports **both** shapes to `assets/app-icons/egg/` and
`assets/app-icons/capsule/`, then copies the chosen shape into the existing
mobile App icon, desktop package icons and both browser favicons. To switch
later, rerun with `--variant capsule`. The desktop `build-icons.py` entry
point delegates to this exporter and defaults to `egg` as well.

Each shape includes:

- An opaque 1024px square PNG for iOS and legacy Android, with no baked corners.
- 512px, 192px and 64px white-background PNGs and a multi-size favicon ICO.
- A rounded desktop tile PNG, ICNS and multi-size Windows ICO.
- An Android transparent foreground inside the central 66/108 safe circle,
  plus an alpha-only monochrome mask. Expo supplies the white background.
- An editable square white-background App icon SVG and transparent SVG symbol.
- A white rounded PNG tile with a subtle edge for README headings (`readme-icon.png`).

Android's launcher applies its own mask, and iOS also masks the full square.
See the [Expo icon configuration](https://docs.expo.dev/develop/user-interface/splash-screen-and-app-icon/)
and [Android adaptive icon guide](https://developer.android.com/develop/ui/compose/system/icon_design_adaptive).

If editing the geometry, rerender the SVGs at 2048×2048 with transparency into
the PNG masters before running the exporter. Preserve the selected color,
uniform 26-unit stroke, 180° symmetry and spacing. In-app companion illustrations
are separate assets and are not consumed by this exporter.

Client builds consume the exported files directly. Mobile native projects must be regenerated
with Expo Prebuild and rebuilt for an installed App's launcher icon to change;
updating JavaScript alone cannot replace an installed native icon.
