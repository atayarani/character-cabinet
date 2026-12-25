// A byte-based approximation for the preview, not a model's tokenizer.
const encoder = new TextEncoder();

export function estimateCardDataTokens({ data } = {}) {
  if (!data) return 0;
  const text = [
    data.name ?? data.char_name,
    data.description ?? data.char_persona,
    data.scenario ?? data.world_scenario,
    data.first_mes ?? data.char_greeting,
    data.mes_example ?? data.example_dialogue,
    data.personality, data.creator, data.creator_notes,
    data.system_prompt, data.post_history_instructions,
    ...(Array.isArray(data.tags) ? data.tags : []),
    ...(Array.isArray(data.alternate_greetings) ? data.alternate_greetings : []),
  ].filter(value => typeof value === 'string' && value.trim()).join('\n');
  return Math.ceil(encoder.encode(text).byteLength / 4);
}
