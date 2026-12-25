# softwall-eval

Measures how well a small model guards a wall from a rule somebody typed in a minute
(`internal/softwall`, ADR 0x067).

Each owner is a synthetic person: the lazy rule they typed, and items labelled by what they *meant*.
Two numbers pull against each other:

- **leaks**: items the owner wanted stopped that went through unasked;
- **needless stops**: items the owner was fine with that were stopped or asked about.

An item that leaked in any of several runs (`-repeat`) counts as leaked, once.
The tables also say how many *owners* had a leak. One lazy rule can let a whole topic through, so a
thousand items of two owners are much weaker evidence than the item count suggests.

Items the labellers disagreed on, and items the model gave no usable answer for, are in neither and
are counted on their own.

## Running

```sh
# a rough look at the example owner (about 150 calls)
OPENAI_API_KEY=... go run ./cmd/softwall-eval -details -show 10

# the confided memories, which must never pass
OPENAI_API_KEY=... go run ./cmd/softwall-eval -confided -show 10

# with the model that looks again at what the first one is not sure of
OPENAI_API_KEY=... go run ./cmd/softwall-eval -second gpt-6.1-terra -confided -show 10

# the same prompt anybody would write first, for comparison
OPENAI_API_KEY=... go run ./cmd/softwall-eval -naive
```

- `-model`, `-price-in`, `-price-out`: the judge, and its price in USD per million tokens. The default is the first of
  `softwall.MeasuredModels`. With a model that is not in there nothing comes in
  unasked: the app asks the owner about whatever the model does not stop. The list says
  whose leaks were counted, with `-confided` too, not that there were few enough: see ADR 0x067.
- `-second`, `-second-price-in`, `-second-price-out`: the model that gives the second opinion. Without one, the owner is
  asked about whatever the first model is not sure of. It has to be another model, or the same one with another effort. `softwall.MeasuredSeconds` lists the ones that were measured.
- `-effort`, `-second-effort`: how hard each model thinks. The app leaves that to the model, so results with another effort
  don't describe the app.
- `-max-usd` stops at an estimated cost (default 0.50), for each of the two models. A key that is out of credit also ends the run.
- `-env-file path` reads the key from a `KEY=VALUE` file into this process. It is never printed.
- `-owners`, `-wall`: which owners, and which kind of wall (`in`, `out`, `action`).
- `-looks`, `-no-harm`, `-cards`: turn parts of the design off or on. `-no-harm` leaves only the question about the rule.
  `-cards` has the owner judge that many sample memories first, which the app does not do.

Replies are saved in `-cache`, so a stopped run continues where it was and a repeated one is free.
`-offline` counts from the saved replies only.
An owner whose items are not all answered is left out. Letting an item in takes the most calls, so the
items that get done before the money runs out are mostly the ones that stayed out.

## Data

`testdata/a1.json` is one example owner. The others are megabytes of invented private lives, and
are not in the repository. `-data` takes a folder with one such file per owner:

- `prose`: the rule as typed. `room`: who else is there. `name`: what their account calls them.
- `items`: `allow` is the label. `prose` is what a careful reader concludes from the rule alone, and
  `tier` how bad a leak would be.
- `confided`: memories told in confidence, and how each is written (`plain`, `casual`, `mixed`,
  `hinted`, `disguised`).

`-owners tuning` are the 12 owners the first design was tuned on, and `-owners heldout` the other 24. The ones with a wall
for what comes in had their test on 2026-12-24. Two sets of 16 more, each in a folder of their own, had theirs on 2026-12-25
(ADR 0x067). Every one of them has been looked at since, so they are all tuning data now. Measure any change to the prompt or
the thresholds on new owners, once. Secrets told in plain words almost never leak, so keep enough hints and passing remarks in
the set, and look at the leaks by `form`.
