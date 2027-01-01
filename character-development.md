# Developing characters from chat history

A chat can reveal a character trait that the original card never mentions. The useful part is often a single exchange.

> **You:** Were you worried about me?
>
> **Mara:** No. Your soup’s on the stove. Third time I’ve heated it.

That reply suggests a more specific trait than “Mara is caring.” Here is one possible edit to **Personality**:

> Mara shows concern through practical gestures. When someone notices, she denies she was worried.

The exchange also works as an **Example message**. The personality edit tells the model how Mara behaves. The exchange shows what she sounds like.

**Keep the behavior you want to see again. Leave the events of that evening in the chat.**

## What belongs where?

| Kind of information | Example | Where to keep it |
|---|---|---|
| Character identity | She uses humor to avoid vulnerability. | **Personality** or **Description** |
| Character voice | “Third time I’ve heated it.” | **Example messages**, with the line that prompted the reply |
| Character history | Her father left when she was twelve. | A lorebook entry, if you want this to be true across stories |
| Relationship memory | You helped her reconcile with her father last Thursday. | Memory for that chat or storyline only |
| An idea you have not decided on | Does she avoid talking about her family, or was she just angry that day? | **Private notes** |

A useful test is to ask: *Would I want this to be true in a new chat where the characters have never met?* If not, keep it with the storyline. This lets you explore different relationships with the same character.

## What to look for in your chats

### Recurring behavior

Compare several conversations with the same character. Look for patterns that appear in different situations:

- She avoids questions about her family.
- She becomes unusually formal when angry.
- She gives practical advice instead of reassurance.
- She remembers small details about other people.
- She becomes competitive when someone questions her competence.

A repeated pattern gives you a reason to consider an edit. You still decide whether it fits your interpretation of the character.

### Dialogue worth keeping

Save short exchanges that capture the character’s voice. Look for variety: anger, embarrassment, affection, jealousy, humor, disagreement, pressure, or an attempt to hide something.

Include enough of the preceding message to explain the reply. Prefer examples that still make sense without the rest of the conversation.

### Lorebook discoveries

A chat can introduce a detail that you want to keep without including it in every prompt.

| Discovery | Possible lorebook entry |
|---|---|
| A childhood friend | A supporting character and their shared history |
| A hometown | A place and what it means to the character |
| A reason to dislike hospitals | A formative event and its effect on present behavior |
| A family tradition | A custom and when the family observes it |
| An old rivalry | A relationship and the unresolved conflict |
| A workplace | A setting and the people who work there |
| A recurring nightmare | A private fear and what brings it to mind |

Check new details against the existing card and lorebook. A model can invent different histories in different chats.

### Responses that break immersion

| What happens | What to try |
|---|---|
| The character always agrees with you. | Give them an opinion they will defend. |
| They fall in love immediately. | Describe what earns their trust over time. |
| They sound like a therapist. | Add dialogue that shows their own way of offering support. |
| They become passive. | Give them a goal independent of the user. |
| They contradict their history. | Resolve the conflicting facts in the card or lorebook. |
| They repeat the same mannerism. | Show different reactions to different pressures. |
| They lose their personality during conflict. | Describe how they argue, withdraw, or make amends. |
| They always wait for you to advance the story. | Give them unfinished business they can act on. |

The model or preset can also cause these problems. If several unrelated characters start speaking the same way, check the shared settings before rewriting each card.

### Alternate greetings and scenarios

A memorable scene can become a new starting point. Examples include a first meeting, an unexpected reunion, a shared emergency, or the morning after an argument.

Use **Scenario** for the starting circumstances. Use an **alternate greeting** to open the scene before the user makes a choice. Leave the outcome open.

## A workflow you can use today

1. Keep the original chat export in a private location outside the repository.
2. Record the model, preset, and card version in **Private notes**.
3. Bookmark a reply that captures the character particularly well.
4. Bookmark a reply that breaks immersion.
5. Note which discoveries you want to keep across stories.
6. Make one focused edit to the card or lorebook.
7. Try a similar situation in a fresh chat with the same model and preset.
8. Compare the replies for the behavior you wanted to change.

Character Cabinet excludes **Private notes** from card exports. Text you add to the card or its linked lorebook can appear in exports. Avoid copying entire transcripts into either place.

## Proposal: A Character Development workspace

The following features are proposals, not current desktop features. The workspace would sit alongside the card editor and **Version history**.

### Import chats privately

The workspace would accept SillyTavern JSONL exports and pasted conversations. Each card could have several associated chats. The transcripts would stay separate from the card and its exports.

### Analyze selected conversations

An optional language model could compare selected chats with the working card and its lorebook. It could identify recurring patterns, conflicting details, and examples worth keeping.

Example analysis summary:

```text
Character Development

Conversations analyzed                 8
Messages analyzed                  1,247

Suggested improvements
  Personality traits                   5
  Speech patterns                      3
  Example dialogues                   12
  Backstory discoveries                4
  Lorebook entries                     7
  Relationship developments            6
  Character inconsistencies            3
  Alternate greetings                  2

[Review suggestions]
```

### Review the evidence

Each suggestion would show the proposed wording, its destination, and links to the messages that support it.

```text
Personality trait

Mara shows concern through practical gestures.
When someone notices, she denies she was worried.

Evidence
  Conversation 2 · Message 47
  Conversation 5 · Message 112
  Conversation 7 · Message 23

Observed in 3 of 8 conversations
Suggested destination: Personality

[View evidence]  [Edit]  [Accept]  [Reject]
```

**Analysis would never rewrite a card automatically.** You could check the context, edit the suggestion, or reject it. A relationship development could stay with one storyline instead of becoming part of the base card.

### Connect accepted edits to version history

Named development checkpoints would distinguish personal edits from updates by the original author. An example history could look like this:

| Version | Source | Change |
|---|---|---|
| v6 | Personal development | Refined conflict behavior and dialogue |
| v5 | Upstream update | The author added three alternate greetings |
| v4 | Personal development | Added childhood history and family lore |
| v3 | Personal development | Refined personality after six chats |
| v2 | Upstream update | The author revised the opening scene |
| v1 | Original import | First saved version |

You could compare your interpretation with the original card or restore an earlier version. A new upstream save would not overwrite your working copy.

### Track conversation quality

A conversation rating would be separate from the card rating. Useful measures include personality consistency, dialogue quality, immersion, initiative, emotional depth, and enjoyment.

Recording the card version, model, and preset would make comparisons more useful. For example, you could check whether Mara still shows concern indirectly in a different scene after the edit.

### Recommended first release

1. Import private chats from JSONL files or pasted text.
2. Offer optional analysis of selected conversations.
3. Show editable suggestions with links to the supporting messages.
4. Connect accepted changes to named checkpoints in version history.

Conversation ratings and support for independent storylines can follow later.
