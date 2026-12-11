# Built-in onboarding catalogue

What the new-account chooser offers when a deployment sets `ONBOARDING_CATALOGUE=builtin`
(ADR 0x057). The shape is `onboarding.Catalogue`; `system_prompt_file` paths are relative to
`catalogue.json`.

A starter can be the no-pictures kind: set `"image_style": "none"` on its inline `personality` and
the account that picks it starts with image generation and expressions off. (`expressions_enabled`
sets expressions on its own; `"none"` always wins.)

One starter per category: Eddy (companion), Pip (work), Saffron (cooking), Atlas (learning),
Quill (creative) and Wren (exploring). Their prompts come from WhatIff's personality generator.

A self-hosted deployment can copy this directory, edit it, and point
`ONBOARDING_CATALOGUE` at its `catalogue.json`.
