---
name: godot-ui-control
keywords: [godot ui, godot control, godot theme, интерфейс godot, меню godot]
description: Implement Godot Control layouts, themes, focus, and headless checks for menus and HUDs.
---

# Godot ui control

1. Read `project.godot` and inspect the scene tree, base viewport, and stretch settings. Check the project's Godot version before applying an API example.
2. Anchor standalone panels. Let `Container` nodes place their children using size flags and margins. Use `CanvasLayer` for a HUD that stays fixed while the camera moves.
3. Reuse shared `Theme` resources, set focus on open, and ignore mouse input on purely decorative controls where needed.
4. Exercise layout after Godot settles deferred sizing. Check keyboard, gamepad, mouse, and more than one representative viewport size.

Load `references/layout-and-theming.md` with `load_skill` ID `godot-ui-control` for implementation patterns.
