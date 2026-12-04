# Beacon UI pilot baseline

Source: Gektor session `32607bda`, December 4, 2026, model `gpt-6.2-sol`.
The implementation turn starts at archive record index 34 (zero-based).
This is an observed baseline with a completed pilot and recorded checks.

| Measure | Implementation turn |
| --- | ---: |
| Wall time | 650.568 s |
| Model steps | 89 |
| Parent tool calls | 145 |
| Browser calls | 27 |
| Cumulative reported input tokens | 6,758,790 |
| Reported cached input tokens | 6,643,827 |
| Input outside the reported cache | 114,963 |
| Reported output tokens | 22,479 |

The delegate separately reported 44.332 seconds, 8 model steps, 36 tool
executions, 150,139 input tokens, 119,497 cached input tokens, and 2,658 output
tokens. Keep those figures separate when comparing parent totals.

Repeat the Monitors pilot from the same starting tree, with the NaïveProxy
UI reference and Melodix Go guides in their original directories. Check
that an edit survives reload, theme and history controls work, a synthetic
SSE event updates the intended row, and the page does not scroll horizontally
at 360 or 1280 pixels. Run Go tests, vet and build. Compare the verified diff,
manual file copying, rounds, timing, browser output, and token counts.
