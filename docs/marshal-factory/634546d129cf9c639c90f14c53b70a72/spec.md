# An item that cannot start says the repository can't be read

## The problem

Four approved items waited in the queue with free lanes and nothing recorded
against them. The project's access token did not cover its private repository, so
GitHub answered "404 Not Found" to every read. The factory needs the target
branch's head before it can start an item. It never got one, skipped the items on
every pass, and told nobody: no question, no log line, health clean. The queue
said they were next.

An item that has already started does raise a question when its repository can't
be read. One that has not started does not, because the failed read comes back as
part of the observation and not as an error.

## What changes

**R1. A refused read is a question.** When the forge refuses the repository of an
item that has not started (401, 403 or 404), the item asks at once. The question
gives the forge's own answer.

**R2. A missing branch is a question.** When the repository can be read but has no
branch with the target's name, the item asks and names the branch.

**R3. An unclear failure waits first.** A failure the factory cannot sort, such as
git exiting with an error and no more detail, is retried like an outage. It becomes
a question after ten minutes, and it is logged from the first attempt.

**R4. It carries on by itself.** When a later read finds the branch, the question
closes and the item goes back to the queue. Nobody has to press Retry.

**R5. Retry starts it properly.** A Retry on an item that has not started returns it
to the queue, so it still reads its base commit before a worker starts.

**R6. Plain words.** The Studio says "The repository can't be read" and points at the
project's access token. It does not talk about a pull request or its checks, since
there is none yet.

## What stays the same

- Items that have started keep their questions and their wording.
- A rate limit is waited out, with no question.
- An item that is held raises nothing while it is held.

## Not included

- Checking the token when a project is added or a plan is approved.
- Changing which token a project uses.
