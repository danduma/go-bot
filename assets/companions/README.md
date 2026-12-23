# Kami companions

Eight user-selected characters, each with exactly four square transparent PNG
masters: `original`, `thinking`, `working`, `daydreaming`. The default is the third
supplied character, **headphone-fluff**. Character order and translated-name keys
are in `frontend/src/companions/catalog.ts`.

Keep each character's species, body proportions, colors, fur/shell, clothes and
signature accessories intact. Only the headphone creature wears headphones.
The working pose sits sideways at a laptop on a visible little table.

Generate runtime encodings with Python 3 and Pillow:

```sh
python3 scripts/build-companion-assets.py
```

This writes shared 512px PNGs (native) and WebPs (Web/desktop) under
`frontend/src/assets/companions/`. All clients consume the same art. Client
builds use the exported files directly and do not call any image service.

Assistant message avatars always use `original`. Only the floating companion at
the top center of the **mobile main chat** changes state: before the first reply
content it thinks, after the first content it works until the turn ends, then it
daydreams. Other chats and Web/desktop avatars stay original. Settings can preview
all four states. Selection is local to each client, with no backend writes.
The user profile uses the headphone-fluff original as its fixed default; an
existing custom user photo takes precedence. Changing the Assistant companion
does not change this default profile image. Floating activity labels end with
an ellipsis and size naturally to their translated text.

The implementation and acceptance plan is in
`docs/companion-avatars-plan.zh-CN.md`. Generation prompts, supplied references and
visual review sheets are preserved under
`output/brand/kami/companion-prototypes-28/`.
