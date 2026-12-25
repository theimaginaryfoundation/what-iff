# Package: `internal/softwall`

## Role

Decides whether one thing may cross a wall, from a rule a person wrote in their own words (ADR 0x067).
It knows nothing about chats, memories or providers: the caller passes a rule, a text and a function that calls a small model.

## Responsibilities

- `Judge.Decide` turns a `Policy` (kind of wall, who the owner is, who else is there, the rule, the owner's rulings) and one item into `Pass`, `Ask` or `Hold`, with a reason for the owner.
- An item the owner ruled on gets that ruling and no model call; only spacing may differ.
- `AskRisk` scores how likely the owner is to object, and `AskHarm` how bad a leak would be whatever the rule says; an item that scores `MindFrom` or more on harm never passes, and from `GraveFrom` it counts as told in confidence and is held when the rule is no help.
- `Policy.Owner` goes into both questions: without it the model takes the owner for one more person in the room.
- An item passes only when `DefaultLooks` looks in a row find the risk below `PassBelow` and the harm below `MindFrom`.
- Fails closed: a failed call or an unusable answer means `Ask` with `Decision.Unjudged` set, a policy without a rule means `Hold` with `ErrNoRule`, and so does a kind of wall it does not know.
- `MeasuredModels` names the models the thresholds were measured on; a caller must not let the word of another one pass.

## Key types and entry points

- `Judge` — `Decide`, and `Harm` for whoever needs only the second question: the app marks what the rule stopped as private with it, and the evaluation uses it.
- `Policy`, `Ruling`, `Decision`, `Look`.
- `Request`, `Caller` — the one call a caller has to provide.

## Notes

- `prompt.go` holds the wording, tuned with `cmd/softwall-eval`; measure a change there before it ships.
- `Decision.Reason` can repeat what the item says, so it must never be shown on the far side of the wall.
- `KindOut` and `KindAction` were measured with an earlier wording and are not used by the app yet.

## Tests

- `softwall_test.go` — verdicts at the thresholds, rulings, the harm question, repeated looks, and failing closed.
