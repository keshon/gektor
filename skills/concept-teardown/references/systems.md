# Systems pass

- Materialize each player verb as input, prerequisites, feedback, state changes, and failure. Trace what returns after save and load.
- Multiply content and state counts. Check conflicting rules, unreachable states, dominant strategies, softlocks, repeated content, and unexpected player behavior.
- Separate simulation, authored data, persistence, and presentation at the points where they interact. Model one ordinary scenario and one hostile edge case with concrete values.
- Rank failures by likelihood and cost. Identify the first system to prototype and what to measure when testing it.
