# Built-in onboarding catalogue

What the new-account chooser offers when a deployment sets `ONBOARDING_CATALOGUE=builtin`
(ADR 0x057). The shape is `onboarding.Catalogue`; `system_prompt_file` paths are relative to
`catalogue.json`.

A starter can be the no-pictures kind: set `"image_style": "none"` on its inline `personality` and
the account that picks it starts with image generation and expressions off. (`expressions_enabled`
sets expressions on its own; `"none"` always wins.)

Eddy is the maintainers' starter. **Pip, Saffron, Atlas and Quill are placeholders**: short
prompts written to make the chooser demonstrable, to be replaced by real starters.

A self-hosted deployment can copy this directory, edit it, and point
`ONBOARDING_CATALOGUE` at its `catalogue.json`.
