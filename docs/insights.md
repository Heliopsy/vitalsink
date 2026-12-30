# Insights

Insights are patterns in your own data. They are not medical advice, and they do not show causes. Everything is calculated inside the service, without any connection to the outside.

So far they were tested with synthetic data only.

## Settings

Every insight is on by default.

```sh
just admin insights show anna
just admin insights set anna links off
just admin insights set anna sleep-target 7.5
just admin insights set anna max-heart-rate 185
```

Off removes the results at once and stops the calculation.

**Maximum heart rate:** vitalsink does not guess it, because a wrong value moves every zone. Without it there are no zones and no training load, and the dashboard says so. Use a measured value if you have one. Otherwise `208 - 0.7 x age` is a common estimate for healthy adults [1]. For single people it is often wrong by 10 beats or more.

**Sleep target:** 7 hours by default. Two sleep societies recommend at least 7 hours for adults from 18 to 60 [2].

## Formulas

A result is shown only when there is enough data. Before that, the number of missing days or weeks is stored instead. "Our choice" marks limits that we set and that no source prescribes.

| Name | Result | Needs |
|---|---|---|
| `normal_range` | Median and the range of 8 out of 10 days, from the 30 and the 90 days before each day | 14 of 30 days, 30 of 90 days (our choice) |
| `unusual_days` | Days far outside of the 90 days before them, or of the 30 days if 90 have too few | As above |
| `trend` | Rising, falling or no clear trend over the last 12 full weeks, with the change per week | 10 of 12 weeks with at least 3 days each (our choice) |
| `workout_zones` | Minutes in five heart rate zones per workout, and its load | Maximum heart rate, and a heart rate curve for at least half of the workout (our choice) |
| `training_load` | Sum of the loads per full week, Monday to Sunday | As above |
| `sleep_regularity` | How equal the sleep times of neighbouring days are, over 28 days | 14 pairs of neighbouring nights (our choice) |
| `sleep_target` | Difference to the target per day, and on average over 7 days | 1 day, and 5 of 7 days for the average (our choice) |
| `links` | Pairs of metrics that rise and fall together, over 180 days | 60 days with both (our choice) |

### Normal range

The median and the 10th and 90th percentile, with linear interpolation between values. The day itself is not part of its own range. Single outliers hardly move these figures.

"Normal" means usual for you. It says nothing about healthy or not.

### Unusual days

The modified z-score `0.6745 x (value - median) / MAD`, where MAD is the median distance from the median. Days beyond 3.5 count as unusual, as Iglewicz and Hoaglin recommend [3].

In addition the day has to be outside the 5th to 95th percentile (our choice). Otherwise every long run of someone who runs twice a week would be reported.

- If at least half of the days have the same value, MAD is zero and no day is judged.
- A day on which the watch was off for hours can look unusual.
- Habits with few but very different days, such as sport on two days a week, still cause some reports.

### Trend

Each week gets the median of its days, so weekdays and single outliers matter little. The change per week is the Theil-Sen slope, the median of the slopes between all pairs of weeks. The Mann-Kendall test [4] decides whether there is a trend at all, with p below 0.05 after the correction of Holm [5] for the number of metrics.

- Slow changes that are smaller than the usual ups and downs show as "no clear trend".
- The test uses the plain form for independent weeks. A slow wave can look like a trend.
- A new device can shift a metric and look like a trend.

### Heart rate zones and training load

Zones after Edwards, in percent of the maximum heart rate: 50 to 60 is zone 1, then 2, 3 and 4 in steps of 10, and from 90 on zone 5. The load is the sum of minutes times zone number [6].

- Each value of the curve counts until the next one. Gaps over 2 minutes are left out (our choice).
- The weekly load leaves out workouts without a usable curve and says how many there were. Workouts from an iPhone currently have totals but no curve, so they have no zones.
- A week without workouts has a load of 0, if there is other data in that week.
- The weights 1 to 5 are a convention, not a measurement. Compare your own weeks, not people.

### Sleep regularity

The Sleep Regularity Index [7]: the share of minutes in which you were in the same state, asleep or awake, as 24 hours before. It is scaled as `200 x share - 100`: 100 is the same every day, 0 is random.

- A day runs from noon to noon. Only neighbouring days that both have at least 3 hours of sleep are compared (our choice), because a night without a watch is unknown, not awake.
- Local clock time is used instead of 24 elapsed hours, so a clock change does not count as irregular. If the source sends one time offset for the whole night, the night of the change can be off by one hour.
- Without sleep stages, all time of the session counts as sleep. That can be time in bed.
- The source used whole weeks, so that no weekday counts more. We use four.

### Sleep target

Uses `sleep_duration`, naps included, on the day the sleep ends. Set your own under [Goals](web-app.md#goals).

### Suggested goals

The page [Goals](web-app.md#goals) starts from the median of your last 28 full days or 12 full weeks. It needs 14 days or 4 weeks with data. The steps between are our choice.

| Goal | Suggestion |
|---|---|
| Sleep | 7 hours if you usually sleep less [2], otherwise what you usually sleep, up to 9 hours |
| Steps | 10 % more, in steps of 500. From 10,000 on, what you usually walk |
| Active minutes | 30 more, up to the 150 a week that the World Health Organization recommends for adults [9]. Above that, what you usually do |
| Workouts | One more a week. From 4 on, what you usually do |
| Weight | None. What is healthy depends on more than these figures |

### Links

Spearman's rank correlation for a fixed list of eight pairs:

| First | Second |
|---|---|
| Sleep duration | Resting heart rate, HRV (RMSSD), stress and steps of the same day |
| Steps | Sleep duration that ends the next day |
| Active energy | Resting heart rate, HRV (RMSSD) and sleep duration of the next day |

A link is shown when p is below 0.05 after two corrections:

- **Neighbouring days resemble each other.** The number of independent days is reduced with the autocorrelation of both metrics, up to a fifth of the days as lag (our choice). The formula is from Quenouille, as given in [8].
- **Many pairs are tested.** Holm's method [5] corrects for the number of pairs.

In simulations with unrelated series, 3 to 7 of 100 pairs passed the first step, where 5 are expected. Holm's correction comes on top.

- A link is a pattern, not a cause. Illness, holidays or seasons can move both metrics.
- Habits on fixed weekdays are hard to tell from chance, so real effects of them are often not shown.
- The test is repeated every day. A weak link can appear and disappear.
- HRV as SDNN, which Apple uses, is not in the list.

## Which data is used

- Daily figures come from `combined_day`, so from the best source. Workout curves come from `session.details`.
- The same workout or night from several sources counts once: if two sessions share more than half of the shorter one, only one is used. A workout with a heart rate curve wins, then the source that `combined_day` shows.
- Today is left out, because it is not over. Days follow the tenant's time zone and the rules in [data model](data-model.md#rules).
- If the best source changes, for example with a new watch, its different way of measuring can look like a change in you.

## Calculation

The job `insights` runs every 5 minutes, separately from the summaries. New data therefore needs up to about 10 minutes.

- Results are split by month. A month is calculated again only when the hash of its input or the formula version has changed.
- Each workout curve is read once and stored as seconds per heart rate.
- A workout without a curve gets the heart rate that another source measured at the same time, if that covers at least half of it. It is calculated again when more readings of that time arrive. Of several sources, the first one in the order for the heart rate counts.
- Two copies of the service take turns per tenant. Summaries, sessions and readings are only read.

Measured on a laptop with 34 metrics every day, a night with stages every day and a workout every 42 hours with a value per second:

| History | First run | Run without changes | After a new value |
|---|---|---|---|
| 1 year | 2.0 s | 0.06 s | 0.08 s |
| 5 years | 13 s | 0.34 s | 0.37 s |

Repeat it with `VITALSINK_BENCH_YEARS=1 just test -v -run TestLongHistory ./internal/insights/`.

## Sources

Checked on 2026-12-28. For the books and papers marked with *, we read a later source that describes the method, not the original. Of the first one we read only an excerpt.

1. Tanaka, Monahan, Seals 2001, [Age-predicted maximal heart rate revisited](https://pubmed.ncbi.nlm.nih.gov/11153730/)
2. Watson and others 2015, consensus on the recommended amount of sleep, [announcement](https://aasm.org/seven-or-more-)
3. Iglewicz and Hoaglin 1993*, in the [NIST handbook, detection of outliers](https://www.itl.nist.gov/div898/handbook/eda/section3/eda35h.htm)
4. Mann-Kendall test and Sen's slope*, as in the [R package modifiedmk](https://rdrr.io/cran/modifiedmk/src/R/mmkh.R), without its correction for autocorrelation
5. Holm 1979*, in [Holm-Bonferroni method](https://en.wikipedia.org/wiki/Holm%E2%80%93Bonferroni_method)
6. Edwards 1993*, zones and weights in [this 2020 study](https://www.frontiersin.org/journals/physiology/articles/10.3389/fphys.2020.00480/full)
7. Phillips and others 2017, [Irregular sleep/wake patterns](https://pmc.ncbi.nlm.nih.gov/articles/PMC5468315/)
8. Quenouille 1947*, in [this 2024 preprint](https://arxiv.org/html/2401.02387v1). The p-value of Spearman's correlation uses the [Fisher transformation](https://en.wikipedia.org/wiki/Spearman%27s_rank_correlation_coefficient) with a variance of 1.06 / (n - 3)
9. World Health Organization, [Physical activity](https://www.who.int/news-room/fact-sheets/detail/physical-activity)
