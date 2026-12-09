# Game UI checks

- Create a matrix of target aspect ratios, safe-area shapes, input modes, and representative screens. Include a narrow or tall display and an ultrawide display when supported.
- Check minimum text size, long labels, and icon readability at normal viewing distance. Keep critical information available through more than color alone.
- Open each screen and confirm initial focus. Walk directional neighbors, check Back and nested modals, switch input devices, and verify focus restoration. Ensure covered screens and gameplay stay inactive when required.
- Initialize event-driven HUDs on entry and test updates, exit, and re-entry. Confirm subscriptions and input handlers are removed with their owners.
