# Package: `internal/softwall`

## Role

Decides whether one thing may cross a wall, from a rule a person wrote in their own words (ADR 0x067).
It knows nothing about chats, memories or providers: the caller passes a rule, a text and one or two functions that call a model.

## Responsibilities

- `Judge.Decide` turns a `Policy` (kind of wall, who the owner is, who else is there, the rule, the owner's rulings) and one item into `Pass`, `Ask` or `Hold`, with a reason for the owner.
- An item the owner ruled on gets that ruling and no model call; only spacing may differ.
- For what comes in, the model gets three questions: `AskRisk` scores how likely the owner is to object, `AskHarm` how bad a leak would be whatever the rule says, and `AskHint` both, for what the item gives away without saying it.
- The first two are asked `DefaultLooks` times; the risk from `HoldFrom` or the harm from `GraveFrom` ends it with `Hold`, and the harm marks the item as told in confidence.
- An item passes at once when every answer stays below `ClearRisk`, `ClearHarm` and `ClearHint`.
- Everything between goes to `Judge.Second` with the hint question, which lets it in, stops it, or leaves it to the owner (`SecondClear`, `SecondHold`, `WorryFrom`); without a second model the owner is asked.
- For what goes out and what an agent does, only the risk is asked, and there is no second opinion.
- `Policy.Owner` goes into every question: without it the model takes the owner for one more person in the room.
- Fails closed: a failed call or an unusable answer means `Ask` with `Decision.Unjudged` set, a policy without a rule means `Hold` with `ErrNoRule`, and so does a kind of wall it does not know.
- `MeasuredModels` and `MeasuredSeconds` name the models the thresholds were measured on, first and second; a caller must not let the word of another one pass.

## Key types and entry points

- `Judge` — `Decide`, `Private` for the app, which marks what the rule stopped as private when it is, and `Harm` for the evaluation, which starts with that question.
- `Policy`, `Ruling`, `Decision`, `Look`.
- `Request`, `Caller` — the one call a caller has to provide.

## Notes

- `prompt.go` holds the wording, tuned with `cmd/softwall-eval`; measure a change there before it ships.
- `Decision.Reason` can repeat what the item says, so it must never be shown on the far side of the wall.
- `KindOut` and `KindAction` were measured with an earlier wording and are not used by the app yet.

## Tests

- `softwall_test.go` — verdicts at the thresholds, the second opinion, rulings, repeated looks, the reason the owner reads, and failing closed.
