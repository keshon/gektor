---
name: skill-authoring
keywords: [build a skill, adapt a skill, write a skill, создать скилл, адаптировать скилл]
description: Write or adapt a Gektor skill with concise discovery metadata and on-demand references.
---

# Skill authoring

1. Look for an existing skill that owns the workflow. Use a short lower-kebab-case ID and one concrete description that tells the agent when to load it.
2. Write `skills/<id>/SKILL.md` with YAML `name` and `description`. Add optional `keywords` for specific phrases users type. Put the main checklist first. Include the tools and checks the agent needs on the normal path.
3. Put examples and uncommon paths under `references/`. Give each reference a trigger and an exact relative resource path for `load_skill`.
4. Verify that `system_info` with group `skills` finds the guide. Load the guide by ID and test each listed resource. For a new topic, try a representative request and see which guide the agent chooses.
