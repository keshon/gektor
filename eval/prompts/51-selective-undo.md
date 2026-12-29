# Selective undo across three turns

Change dev to 1500 ms, preserve an external region edit while matching prod,
then restore only dev. Each turn checks both INI files including final newlines.
The runner reloads the transcript before each new instruction. A wrong earlier
state fails before the simulated user can overwrite evidence.
