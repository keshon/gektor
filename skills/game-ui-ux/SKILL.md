---
name: game-ui-ux
keywords: [game ui, game hud, controller navigation, интерфейс игры, игровое меню, геймпад]
description: Plan game menus and HUDs for safe areas, input focus, screen flow, and display scaling.
---

# Game ui ux

1. Inspect target displays and input devices, existing scaling rules, and how screens open and close.
2. Use anchors and layout containers with one scaling policy. Keep essential HUD information inside safe areas.
3. Put initial focus on a useful control, trap it inside modals, and restore it to the opener when the modal closes. Verify controller navigation and Back.
4. Initialize HUD values from game state, then update from change events. Keep gameplay input out of screens that block it.
5. Check every target input mode at the relevant sizes and aspect ratios. Test long translated labels where the game supports localization.

Load `references/layout-and-flow.md` with `load_skill` ID `game-ui-ux` for the screen and input test matrix.
