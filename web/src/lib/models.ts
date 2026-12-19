// Model chip labels. A Pi model value names its platform: "chatgpt/<id>"
// runs on the ChatGPT plan, every other Pi model is an OpenRouter id.

import type { AgentKind } from './types';

/** Short chip label for a model id: "opus" → "Opus", "deepseek/deepseek-v4.1-flash" → "deepseek-v4.1-flash". */
export function modelLabel(id: string): string {
  const base = id.includes('/') ? id.slice(id.lastIndexOf('/') + 1) : id;
  return id.includes('/') ? base : base.charAt(0).toUpperCase() + base.slice(1);
}

/** A Pi model value that runs on the ChatGPT plan starts with this; every other Pi model is an OpenRouter id. */
export const CHATGPT_PREFIX = 'chatgpt/';

/** The platform a Pi model value runs on, as the app names it. */
export function piPlatform(model: string): 'ChatGPT plan' | 'OpenRouter' {
  return model.startsWith(CHATGPT_PREFIX) ? 'ChatGPT plan' : 'OpenRouter';
}

/**
 * Chip label for an agent's model: a Pi model names its platform, since the
 * same model can run on both ("gpt-5.5 · ChatGPT plan", "gpt-5.5 · OpenRouter").
 */
export function agentModelLabel(kind: AgentKind, model: string): string {
  if (kind !== 'pi' || !model) return modelLabel(model);
  return `${modelLabel(model)} · ${piPlatform(model)}`;
}
