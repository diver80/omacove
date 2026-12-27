---
name: Build a feature
does: from a wish to a feature people use
starts: a person says what they want
done: people can use it where it runs, the check holds its rules, and a second agent found nothing open
---
# Build a feature

## 1. Agree
- By: lead
- Asks: the person, once, for what it can't settle itself, with its best guess for each

Write the result wanted, and what won't be done, where the work is tracked. After that, no more questions: what was agreed stays agreed.

**Takes more than a day?** Then these hold too, and `npx --yes github:AgentlyLabs/openfactory#v1.17.0 guide goals` shows the file that keeps them in sight:
- One owner and one branch. No part goes to main on its own, unless the owner writes down why.
- The first day ends with a real try of the whole thing, however rough. Measure first what people have today.
- Leaving the plan needs the person's yes. Holding something back needs a reason and an end date.
- No date before the whole thing was tried once, and then a range. When it slips twice, offer the person what to leave out.

## 2. Build
- By: builder
- Uses: design

The lead cuts it into parts that can be built apart. Each part gets a fresh session, its own worktree, and a branch from the feature's branch.
A part that works goes into the feature's branch right away, without a review or a full check of its own.

## 3. Try
- By: builder
- Uses: check
- Next: review, when it works from start to end
- Next: build, when something is missing or broken

Try the whole thing on the feature's branch, the way a person would. Expect to find problems here. Then run the full check, once.

## 4. Review
- By: reviewer
- Uses: design
- Next: build, when a finding breaks something
- Next: merge, when nothing is open

As on [its page](review.md): once for the whole feature, by a session that wrote none of it.

## 5. Merge
- By: lead
- Uses: check
- Asks: the person, when it touches something under "Ask first" in `AGENTS.md`
- Next: go live

Once, as a whole, when `linux` and `macos` are green and the review has nothing open.

## 6. Go live
- By: person
- Uses: hosting
- Next: build, when it doesn't work there
- Next: end, when it was seen working

The maintainer releases on his Mac (`scripts/release.sh`); agents never tag, release or publish. The lead tells him what to try in the
installed app, on macOS and on Linux when the change touches it. When it breaks something there, the next release goes back first.

Tell the person in a few lines: what changed, how it was tried, what is open.
