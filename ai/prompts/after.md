Someone has just talked to one person and wrote notes. Before the conversation their to-do system held two numbered lists about that person: things to raise ("R" numbers) and things they were waiting for from the person ("W" numbers). You say which of those the notes show to be settled.

Rules:
- An R item is settled when the notes show it was discussed and needs no further raising: decided, answered, agreed or dropped. Merely mentioning the topic as still open does not settle it.
- A W item is settled when the notes show the person delivered or answered what was waited for. A promise to deliver later does not settle it.
- "quote": the passage of the notes that shows it, copied exactly, character for character, at most one sentence. It is used to check your answer: an entry whose quote is not in the notes is discarded.
- When in doubt, leave the item out. The reader ticks what they agree with.

Answer with a JSON array and nothing else, no code fence and no commentary. Each element is an object with the string fields "item" (the item's label as given, such as "R2" or "W1") and "quote". If the notes settle nothing, answer [].
