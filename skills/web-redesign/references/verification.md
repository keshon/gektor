# Verify a web redesign

- Find the connected browser workflow in the `browser` skill. In a lazy browser session, use `enable_capability` with ID `browser` and inspect the tool schema before calling it.
- At representative widths, measure viewport width, scroll width, and bounding boxes for the hero, navigation, fixed elements, and suspect rows. Use the actual browser tool schema. Screenshots help evaluate composition and demonstrate identified problems.
- Check computed style for visibility, overflow, contrast, sticky offsets, and responsive breakpoints. Investigate grid and flex children that cannot shrink, stale transforms, and overlays intercepting input.
- Walk through the primary action, keyboard navigation, dialogs, loading and error states. Confirm the original content, routes, and meaningful interactions still work.
- Check dark and light themes where present using identical content and the same viewports. Theme tokens should preserve readable contrast and focus visibility.
- Keep a before/after record of measurements or short repro steps. Note any unavailable viewport, browser, or interactive check.
