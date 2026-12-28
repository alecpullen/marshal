# A broken tool call is not an answer

## What went wrong

On 29 December the reviewer of pull request #923 worked for 18 minutes and then sent this as its whole message:

```
<｜DSML｜ invoke name="read" string="true">/home/…/ff95c75b6acbdd41</｜DSML｜ parameter>
</｜DSML｜ invoke>
</｜DSML｜ calls>
```

That is DeepSeek's own tool-call markup, damaged, sent as text by the provider instead of a tool call. Marshal took it as the turn's final answer. The review was lost and the item stopped for a person.

Marshal already recovers a well-formed call written as text (JSON, or `<tool_call>` blocks), and already asks once more when a model stops after only saying what it will do. Damaged markup passes both checks.

## What changes

- **D1.** A message with no tool call that is nothing but a model's tool-call markup is not a final answer. The model is told its call did not arrive and asked to send it again.
- **D2.** This is asked twice at most in one turn. After that the turn ends as it does today.
- **D3.** Marshal never guesses the call from damaged markup, because a guessed argument could act on the wrong file.

## What stays

- A well-formed call written as text is still run.
- An answer that mentions or quotes such markup beside other words is an answer.
- A response cut off by the length limit is handled as it is today.
