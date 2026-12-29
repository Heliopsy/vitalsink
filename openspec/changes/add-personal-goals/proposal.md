## Why

vitalsink shows the goals of a watch, but people cannot set their own, except for sleep. A goal of one maker also disappears when somebody changes the watch.

## Status

Proposal only.

## What Changes

A person sets goals for steps, sleep, active minutes and workouts, per day or per week. Today shows how far they are, and the pages show how many days or weeks in a row they reached a goal.

## Capabilities

### New Capabilities

- `personal-goals`: own goals, progress and streaks

### Modified Capabilities

None. The sleep target of `insights` becomes the sleep goal, so that there is only one.

## Impact

- vitalsink does not suggest goals and does not judge. There is no reminder to move, and a missed day is stated without comment.
- A changed goal must not rewrite the past, so each goal has the day from which it counts.
- A streak has to allow for days without data and for rest. The rule has to be simple enough to explain in one sentence.
