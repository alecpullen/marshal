# Reviewers leave the factory's own files alone

## Problem

The first commit of every factory branch is the factory's own. It writes the approved plan, the spec and their approved inputs under
`docs/marshal-factory/<item ID>/`, so they are always in the diff from the review base. A reviewer is not told this.

On 28 December 2026 a reviewer read a plan that said "exactly seven files change", counted nine, and reported the two factory files as a
should-fix. It asked for the pull request description to account for them too. It said both again on the next review. The builder could
do nothing about either, and with every code problem fixed they were all that sent the work back for a third round.

The factory's own check of unplanned files (`factoryUnplannedPaths`) already leaves this folder out. The reviewer's prompt should agree.

## What must be true

- **S1.** A reviewer is told that the factory committed that folder, naming the item's own path, and that its being in the diff is expected.
- **S2.** It is told not to report the folder as out of scope, not to count it when a plan says how many or which files change, and not to
  expect the pull request description to mention it.
- **S3.** It is told that a later commit that changes a file in the folder is still a finding.
- **S4.** Every reviewer is told, on Marshal's own agent and on an outside one, on a first review and on a repair review.
- **S5.** Builders' prompts do not change, and neither do the severities or the rule for the description.

## Not in this work

Dropping such a finding in code after a review reports it, and any change to what the factory commits.
