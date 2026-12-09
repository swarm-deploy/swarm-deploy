# Tool loading evaluation — December 9, 2026

Historical results from PR #526, before promotion to the default assistant.

| Variant | Required factual checks | Total cost | Cost per success | Mean duration |
| --- | ---: | ---: | ---: | ---: |
| A: router | 11/21 | $0.066191 | $0.006017 | 5.44 s |
| B: initial loader | 8/21 | $0.060755 | $0.007594 | 5.41 s |
| C51: optimized loader | 21/21 | $0.076352 | $0.003636 | 5.02 s |

C51 also passed 6/6 held-out replays and 14/14 key-case repetitions.
Total cost was 1.15× A; cost per success was 0.60× A.
The final C51 run was sequential after the interleaved A/B/C40 comparison;
Journal history was append-only and the benchmark is not statistically equivalent.
These were factual scenario checks, not proof that all generated prose was accurate.
Historical artifacts and intermediate iterations were removed from the working tree.
They remain available in the original experiment commit a497ff8f651b136aa7b3222a6113b04d71f33b30.
The current build uses the loader without experimental tags; see README.md for regression testing.
