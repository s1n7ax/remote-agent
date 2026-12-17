import { describe, expect, it } from 'vitest';
import { agentModelLabel, modelLabel, piPlatform } from './models';

describe('model chip labels', () => {
  it('keeps Claude models as they were', () => {
    expect(agentModelLabel('claude', 'opus')).toBe('Opus');
    expect(modelLabel('deepseek/deepseek-v4.1-flash')).toBe('deepseek-v4.1-flash');
  });
  it('names the platform of every Pi model, so a model on both is two chips', () => {
    expect(agentModelLabel('pi', 'chatgpt/gpt-5.5')).toBe('gpt-5.5 · ChatGPT plan');
    expect(agentModelLabel('pi', 'openai/gpt-5.5')).toBe('gpt-5.5 · OpenRouter');
    expect(agentModelLabel('pi', 'chatgpt/gpt-5.5')).not.toBe(agentModelLabel('pi', 'openai/gpt-5.5'));
  });
  it('reads a Pi model from before the ChatGPT plan as OpenRouter', () => {
    expect(piPlatform('anthropic/claude-sonnet-latest')).toBe('OpenRouter');
    expect(piPlatform('chatgpt/gpt-6.2-sol')).toBe('ChatGPT plan');
  });
  it('leaves an empty model empty', () => {
    expect(agentModelLabel('pi', '')).toBe('');
  });
});
