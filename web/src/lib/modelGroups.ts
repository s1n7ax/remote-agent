// The Model picker's groups: one per place a run can go (Claude on Claude
// accounts, Pi on the ChatGPT plan, Pi on OpenRouter), so each platform is
// named once instead of on every model.

import type { AgentInfo } from './app.svelte';
import { CHATGPT_PREFIX, modelLabel } from './models';
import type { AgentKind } from './types';

export interface ModelGroup {
  /** "claude", "chatgpt", "openrouter", or another agent's kind. */
  key: string;
  agent: AgentKind;
  /** The group's name on its switch: "Claude", "ChatGPT plan", "OpenRouter". */
  title: string;
  /** What runs there and who pays, in a few words. */
  note: string;
  /** The group's models, each labelled without its platform. */
  models: { id: string; label: string }[];
}

const item = (id: string) => ({ id, label: modelLabel(id) });

/** The key of the group a model value belongs to, whether or not the group lists it. */
export function groupKey(agent: AgentKind, model: string): string {
  if (agent !== 'pi') return agent;
  return model.startsWith(CHATGPT_PREFIX) ? 'chatgpt' : 'openrouter';
}

/** The picker's groups, subscriptions first and pay-per-token last; a group with no models is left out. */
export function modelGroups(agents: AgentInfo[]): ModelGroup[] {
  const out: ModelGroup[] = [];
  const add = (key: string, agent: AgentKind, title: string, note: string, ids: string[]) => {
    if (ids.length) out.push({ key, agent, title, note, models: ids.map(item) });
  };
  for (const a of agents) {
    const ids = a.models.map((m) => m.id);
    if (a.kind === 'claude') {
      add('claude', a.kind, a.label, 'Claude Code on your Claude accounts', ids);
    } else if (a.kind === 'pi') {
      const plan = ids.filter((id) => groupKey('pi', id) === 'chatgpt');
      const router = ids.filter((id) => groupKey('pi', id) === 'openrouter');
      add('chatgpt', a.kind, 'ChatGPT plan', "Pi on your ChatGPT accounts' included usage", plan);
      add('openrouter', a.kind, 'OpenRouter', 'Pi, billed per token, counts toward spend caps', router);
    } else {
      add(a.kind, a.kind, a.label, '', ids);
    }
  }
  return out.sort((x, y) => rank(x.key) - rank(y.key));
}

const ORDER = ['claude', 'chatgpt', 'openrouter'];
const rank = (key: string) => (ORDER.includes(key) ? ORDER.indexOf(key) : ORDER.length);

/**
 * The choice after moving to group g: its model with the same name as the
 * current one when it has it (gpt-5.5 on OpenRouter → gpt-5.5 on the ChatGPT
 * plan), else its first model; and the same effort when g's agent has it,
 * else its middle one.
 */
export function switchTo(
  g: ModelGroup,
  model: string,
  effort: string,
  efforts: string[],
): { agent: AgentKind; model: string; effort: string } {
  const label = modelLabel(model);
  const m = g.models.find((x) => x.label === label)?.id ?? g.models[0]?.id ?? '';
  const e = efforts.includes(effort) ? effort : (efforts[Math.floor(efforts.length / 2)] ?? '');
  return { agent: g.agent, model: m, effort: e };
}
