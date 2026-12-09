# Godot Control patterns

- For a panel outside a `Container`, use an appropriate anchor and offset preset and verify runtime size. Inside a `Container`, inspect minimum sizes and horizontal or vertical size flags. Use `MarginContainer` when the layout needs padding.
- Set base typography and styles in a shared `Theme`. Check the normal, hover, pressed, disabled, and focused states with enough contrast.
- Check `mouse_filter` and draw order if an overlay intercepts input. Focus the initial control after it becomes visible and set neighbors where default traversal is wrong.
- In an existing test scene or harness, open the real screen, wait for layout to settle, and assert control bounds, visibility, and focus. Check sizes that the configured stretch mode actually delivers to the UI. Verify pointer and controller interactions in the running game when available.
