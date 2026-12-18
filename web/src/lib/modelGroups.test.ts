import { describe, expect, it } from 'vitest';
import type { AgentInfo } from './app.svelte';
import { groupKey, modelGroups, switchTo } from './modelGroups';

const agents: AgentInfo[] = [
  { kind: 'claude', label: 'Claude', models: [{ id: 'opus', label: 'Opus' }, { id: 'sonnet', label: 'Sonnet' }], efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
  {
    kind: 'pi',
    label: 'Pi',
    models: ['openai/gpt-5.5', 'deepseek/deepseek-v4.1-flash', 'chatgpt/gpt-6.2-sol', 'chatgpt/gpt-5.5'].map((id) => ({ id, label: id })),
    efforts: ['off', 'low', 'medium', 'high', 'xhigh'],
  },
];

describe('Model picker groups', () => {
  it('groups models under Claude, the ChatGPT plan and OpenRouter, in that order', () => {
    const groups = modelGroups(agents);
    expect(groups.map((g) => [g.key, g.agent, g.title])).toEqual([
      ['claude', 'claude', 'Claude'],
      ['chatgpt', 'pi', 'ChatGPT plan'],
      ['openrouter', 'pi', 'OpenRouter'],
    ]);
    expect(groups[1].models).toEqual([
      { id: 'chatgpt/gpt-6.2-sol', label: 'gpt-6.2-sol' },
      { id: 'chatgpt/gpt-5.5', label: 'gpt-5.5' },
    ]);
    expect(groups[2].models.map((m) => m.id)).toEqual(['openai/gpt-5.5', 'deepseek/deepseek-v4.1-flash']);
  });

  it('names each platform once, never on its models', () => {
    for (const g of modelGroups(agents)) {
      for (const m of g.models) expect(m.label).not.toMatch(/ChatGPT plan|OpenRouter/);
    }
  });

  it('keeps the agents order when the server sends Pi first', () => {
    expect(modelGroups([agents[1], agents[0]]).map((g) => g.key)).toEqual(['claude', 'chatgpt', 'openrouter']);
  });

  it('leaves out a platform with no models', () => {
    const onlyRouter = { ...agents[1], models: [{ id: 'openai/gpt-5.5', label: '' }] };
    expect(modelGroups([agents[0], onlyRouter]).map((g) => g.key)).toEqual(['claude', 'openrouter']);
  });

  it('finds the platform of a model, listed or not', () => {
    expect(groupKey('claude', 'opus')).toBe('claude');
    expect(groupKey('pi', 'chatgpt/gpt-retired')).toBe('chatgpt');
    expect(groupKey('pi', 'anthropic/claude-sonnet-latest')).toBe('openrouter');
    expect(groupKey('pi', '')).toBe('openrouter');
  });
});

describe('switching platform', () => {
  const [claude, plan, router] = modelGroups(agents);
  const piEfforts = agents[1].efforts;

  it('keeps the same model when the other platform has it', () => {
    expect(switchTo(plan, 'openai/gpt-5.5', 'high', piEfforts)).toEqual({ agent: 'pi', model: 'chatgpt/gpt-5.5', effort: 'high' });
    expect(switchTo(router, 'chatgpt/gpt-5.5', 'high', piEfforts)).toEqual({ agent: 'pi', model: 'openai/gpt-5.5', effort: 'high' });
  });

  it("takes the platform's first model when it does not have the current one", () => {
    expect(switchTo(router, 'chatgpt/gpt-6.2-sol', 'low', piEfforts).model).toBe('openai/gpt-5.5');
    expect(switchTo(plan, 'opus', 'max', piEfforts).model).toBe('chatgpt/gpt-6.2-sol');
  });

  it("keeps the effort when the agent has it, else takes the agent's middle one", () => {
    expect(switchTo(plan, 'opus', 'max', piEfforts)).toEqual({ agent: 'pi', model: 'chatgpt/gpt-6.2-sol', effort: 'medium' });
    expect(switchTo(claude, 'chatgpt/gpt-5.5', 'off', agents[0].efforts)).toEqual({ agent: 'claude', model: 'opus', effort: 'high' });
    expect(switchTo(claude, 'chatgpt/gpt-5.5', 'low', agents[0].efforts).effort).toBe('low');
  });
});
