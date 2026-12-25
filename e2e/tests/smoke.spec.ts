import { devices, expect, test, type APIRequestContext, type Locator, type Page } from '@playwright/test';

// One ticket end to end: idea → branching question round → design round →
// build opens a PR → CI → verify attaches proof → in review → the user merges.
// GitHub and the agents are fakes (fakegithub, e2e/agents/*.json).

const GH = 'http://127.0.0.1:17800';
const token = 'e2e-login-token'; // written by start.sh
const headers = { 'X-Requested-With': 'sprintmind', Authorization: `Bearer ${token}` };

async function ticket(request: APIRequestContext, id: number) {
  return (await (await request.get(`/api/tickets/${id}`, { headers })).json()).ticket;
}

/** The answers of a ticket's round `n`, as saved. */
async function answers(request: APIRequestContext, id: number, n: number) {
  const rounds = (await (await request.get(`/api/tickets/${id}`, { headers })).json()).rounds as { n: number; answers: Record<string, { text?: string }> }[];
  return rounds.find((r) => r.n === n)!.answers;
}

async function github(request: APIRequestContext) {
  return (await (await request.get(`${GH}/_control/state`)).json())['e2e/demo'];
}

test('the API refuses calls without the login token', async ({ request }) => {
  expect((await request.get('/api/state')).status()).toBe(401);
  const merge = await request.post('/api/projects/1/pulls/1/merge', { headers: { 'X-Requested-With': 'sprintmind' } });
  expect(merge.status()).toBe(401);
  expect((await request.get('/healthz')).status()).toBe(200);
});

test('a ticket goes from idea to merged', async ({ page, request }) => {
  // Sign in: first the token screen, then a wrong and the right token.
  await page.goto('/');
  await page.getByLabel('Login token').fill('wrong');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByText('wrong login token')).toBeVisible();
  await page.goto(`/#/login?token=${token}`);
  await expect(page.getByRole('dialog', { name: 'Projects' })).toBeVisible();
  expect(page.url()).not.toContain(token); // the pairing token leaves the address bar

  // GitHub tokens: the githubTokenFile token (owner e2e) was imported on
  // start; a token GitHub rejects is refused; an organization's token is
  // added from Settings and shows its owner, repositories and expiry.
  // With no projects the Projects sheet opens on its own; close it first.
  await page.getByRole('dialog', { name: 'Projects' }).getByRole('button', { name: 'Close' }).click();
  await page.goto('/#/settings');
  const tokens = page.locator('section').filter({ has: page.getByRole('heading', { name: 'GitHub tokens' }) });
  await expect(tokens.getByText('githubTokenFile')).toBeVisible();
  await tokens.getByPlaceholder('github_pat_…').fill('revoked-token');
  await tokens.getByRole('button', { name: 'Add GitHub token' }).click();
  await expect(page.getByText(/GitHub rejected the token/)).toBeVisible();
  await tokens.getByPlaceholder('github_pat_…').fill('org-token');
  await tokens.getByRole('button', { name: 'Add GitHub token' }).click();
  await expect(tokens.getByText('e2eorg', { exact: true })).toBeVisible();
  await expect(tokens.getByText('1 repository')).toBeVisible();
  await expect(tokens.getByText('Never expires')).toHaveCount(2);
  const listed = await (await request.get('/api/github/tokens', { headers })).json();
  expect(listed).toHaveLength(2);
  expect(JSON.stringify(listed)).not.toContain('org-token'); // the secret never comes back

  // Settings shows one tab at a time; each tab has its own link.
  const settingsTabs = page.getByRole('navigation', { name: 'Settings sections' });
  await expect(page).toHaveURL(/#\/settings\/accounts$/); // plain #/settings opens Accounts
  expect(await settingsTabs.getByRole('link').evaluateAll((els) => els.map((el) => (el as HTMLElement).innerText.trim()))).toEqual(['Accounts', 'Runs', 'Skills', 'Project', 'Notifications', 'Appearance']);
  await expect(settingsTabs.getByRole('link', { name: 'Accounts' })).toHaveAttribute('aria-current', 'page');
  const headings = page.locator('main h2');
  await expect(headings).toHaveText(['Claude accounts', 'ChatGPT accounts', 'GitHub tokens', 'OpenRouter (Pi)']);
  await expect(settingsTabs.getByRole('img')).toHaveCount(0); // no token or account has a problem
  // An MCP server added in Settings: its header value never comes back, and
  // the name of the app's own server is refused.
  const mcpAdded = await request.post('/api/mcp/servers', {
    headers,
    data: { name: 'e2e-docs', kind: 'remote', url: 'http://127.0.0.1:9/mcp', headers: [{ name: 'Authorization', value: 'Bearer e2e-mcp-secret' }] },
  });
  expect(mcpAdded.status()).toBe(201);
  const mcpList = await (await request.get('/api/mcp/servers', { headers })).text();
  expect(mcpList).toContain('e2e-docs');
  expect(mcpList).not.toContain('e2e-mcp-secret');
  const mcpRefused = await request.post('/api/mcp/servers', { headers, data: { name: 'sprintmind', kind: 'remote', url: 'http://127.0.0.1:9/mcp' } });
  expect(mcpRefused.status()).toBe(400);
  await page.getByPlaceholder('Max — personal').fill('Unsaved label');
  await settingsTabs.getByRole('link', { name: 'Runs' }).click();
  await expect(page).toHaveURL(/#\/settings\/runs$/);
  await expect(headings).toHaveText(['Agent config repo', 'MCP servers', 'Limits']);
  await expect(page.getByText('e2e-docs')).toBeVisible();
  expect((await request.delete('/api/mcp/servers/e2e-docs', { headers })).status()).toBe(200);
  await page.goBack();
  await expect(page).toHaveURL(/#\/settings\/accounts$/);
  await expect(page.getByPlaceholder('Max — personal')).toHaveValue('Unsaved label');
  await settingsTabs.getByRole('link', { name: 'Appearance' }).click();
  await expect(headings).toHaveText(['Appearance']);
  await settingsTabs.getByRole('link', { name: 'Accounts' }).click();
  await expect(page.getByPlaceholder('Max — personal')).toHaveValue('Unsaved label');
  await page.goto('/#/settings/notifications');
  await page.reload();
  await expect(headings).toHaveText(['Notifications']);
  await page.goto('/#/settings/nonsense');
  await expect(page).toHaveURL(/#\/settings\/accounts$/);
  await expect(headings).toHaveText(['Claude accounts', 'ChatGPT accounts', 'GitHub tokens', 'OpenRouter (Pi)']);

  // Add projects from the list of every token's repositories, grouped by
  // owner; each uses its own owner's token.
  await page.goto('/');
  const sheet = page.getByRole('dialog', { name: 'Projects' });
  await sheet.getByRole('button', { name: 'Add project' }).click();
  await expect(sheet.getByText('e2eorg', { exact: true })).toBeVisible();
  await expect(sheet.getByRole('radio', { name: 'other' })).toBeVisible();
  await sheet.getByPlaceholder('Filter repositories').fill('ap');
  await expect(sheet.getByRole('radio', { name: 'other' })).toHaveCount(0);
  await sheet.getByRole('radio', { name: 'app' }).check();
  await sheet.getByRole('button', { name: 'Add project' }).click();
  await expect(page.getByRole('banner').getByRole('button', { name: /app/ })).toBeVisible();
  await page.getByRole('banner').getByRole('button', { name: /app/ }).click();
  await sheet.getByRole('button', { name: 'Add project' }).click();
  await sheet.getByRole('radio', { name: 'other' }).check();
  await sheet.getByRole('button', { name: 'Add project' }).click();
  // The switcher's name also holds "Waiting on you in other projects", so
  // match the project name at its start, and wait for the add to land on
  // e2e/other's board before going anywhere else.
  await expect(page.getByRole('banner').getByRole('button', { name: /^other/ })).toBeVisible();
  const otherId = (await (await request.get('/api/projects', { headers })).json()).find((p: { repo: string }) => p.repo === 'e2e/other').id;
  await expect(page).toHaveURL(new RegExp(`#/p/${otherId}/board$`));
  const state = (await (await request.get(`${GH}/_control/state`)).json()) as Record<string, { tokens: Record<string, number> }>;
  expect(Object.keys(state['e2eorg/app'].tokens)).toEqual(['org-token']);
  expect(Object.keys(state['e2e/other'].tokens)).toEqual(['fake-token']);

  // Delete e2e/other from Settings → Project, which shows only the project
  // open now (e2e/other, just added), not every project. The sheet says what
  // goes, Delete stays off until the exact name is typed, and the app lands
  // on the remaining project's board. GitHub is not touched.
  // Every write GitHub has seen (issues, PRs, comments, merges); reads only count calls.
  const writes = async () =>
    JSON.stringify(Object.values((await (await request.get(`${GH}/_control/state`)).json()) as Record<string, object>).map((r) => ({ ...r, tokens: undefined })));
  const before = await writes();
  await page.goto('/#/settings/project');
  await expect(headings).toHaveText(['other', 'CI watch']);
  // CI watch is off for a new project, so GitHub's workflows are not read.
  await expect(page.getByRole('checkbox', { name: /Open a ticket when a workflow fails/ })).not.toBeChecked();
  await page.getByRole('button', { name: 'Delete project' }).click();
  const confirm = page.getByRole('dialog', { name: 'Delete other?' });
  await expect(confirm.getByText("This can't be undone.")).toBeVisible();
  await expect(confirm.getByText('0 tickets, 0 jobs, 0 schedules and 0 Manager conversations')).toBeVisible();
  await expect(confirm.getByText('No run is working right now')).toBeVisible();
  await expect(confirm.getByText(/Work that was never pushed is lost/)).toBeVisible();
  await expect(confirm.getByText(/GitHub is not touched/)).toBeVisible();
  const remove = confirm.getByRole('button', { name: 'Delete project' });
  await expect(remove).toBeDisabled();
  await confirm.getByRole('textbox').fill('othe');
  await expect(remove).toBeDisabled();
  await confirm.getByRole('textbox').fill('Other');
  await expect(remove).toBeDisabled();
  await confirm.getByRole('textbox').fill('other');
  await expect(remove).toBeEnabled();
  await remove.click();
  await expect(page.getByRole('banner').getByRole('button', { name: /app/ })).toBeVisible();
  await expect(page).toHaveURL(/#\/p\/\d+\/board$/);
  const names = (await (await request.get('/api/projects', { headers })).json()).map((p: { name: string }) => p.name);
  expect(names).toEqual(['app']);
  expect(await writes()).toBe(before);

  // New project creates the repository on GitHub under the chosen owner (an
  // organization here) and puts it on the board; GitHub's refusal is shown
  // and adds nothing. What is left to set up comes with its links.
  await page.getByRole('banner').getByRole('button', { name: /app/ }).click();
  await sheet.getByRole('button', { name: 'New project' }).click();
  const owners = sheet.getByRole('radiogroup', { name: 'Owner' });
  await expect(owners.getByRole('radio')).toHaveText(['e2e', 'e2eorg']);
  await owners.getByRole('radio', { name: 'e2eorg' }).click();
  await sheet.getByLabel('Repository name').fill('app');
  await sheet.getByRole('button', { name: 'Create repository' }).click();
  await expect(sheet.getByRole('alert')).toContainText('name already exists on this account');
  expect((await (await request.get('/api/projects', { headers })).json()).map((p: { name: string }) => p.name)).toEqual(['app']);
  await sheet.getByLabel('Repository name').fill('fresh');
  await sheet.getByLabel('Description (optional)').fill('Made in the app');
  await sheet.getByRole('button', { name: 'Create repository' }).click();
  const made = sheet.getByRole('region', { name: 'New project' });
  await expect(made).toContainText('e2eorg/fresh is on the board.');
  expect(await made.getByRole('link', { name: 'Open on GitHub' }).evaluateAll((as) => as.map((a) => (a as HTMLAnchorElement).href))).toEqual([
    'https://github.com/e2eorg/fresh/settings/branches',
    'https://github.com/e2eorg/fresh/settings/actions',
  ]);
  await made.getByRole('button', { name: 'Go to board' }).click();
  await expect(page.getByRole('banner').getByRole('button', { name: /^fresh/ })).toBeVisible();
  const fresh = (await (await request.get('/api/projects', { headers })).json()).find((p: { repo: string }) => p.repo === 'e2eorg/fresh');
  expect(fresh).toMatchObject({ name: 'fresh', defaultBranch: 'main' });
  await expect(page).toHaveURL(new RegExp(`#/p/${fresh.id}/board$`));
  // Deleting it takes it off the board only: the repository stays on GitHub.
  expect((await request.delete(`/api/projects/${fresh.id}`, { headers })).ok()).toBeTruthy();
  expect(Object.keys(await (await request.get(`${GH}/_control/state`)).json())).toContain('e2eorg/fresh');

  // The demo project (fake agent) via the API.

  const res = await request.post('/api/projects', { headers, data: { repo: 'e2e/demo', agent: 'fake' } });
  expect(res.ok()).toBeTruthy();
  const project = await res.json();

  // A hash-only goto keeps the page that just deleted e2e/other through the
  // UI, and that page could still move back to e2e/app's board after the demo
  // board showed (CI created the ticket there). Reload on the demo board so
  // the ticket is created from a fresh page, then wait for that board.
  await page.goto(`/#/p/${project.id}/board`);
  await page.reload();
  await expect(page).toHaveURL(new RegExp(`#/p/${project.id}/board$`));
  await expect(page.getByRole('banner').getByRole('button', { name: /demo/ })).toBeVisible();
  // The header shows the server's memory and disk use from the first load.
  const load = page.getByRole('banner').getByRole('group', { name: 'Server load' });
  await expect(load).toContainText(/RAM\s*\d+%/);
  await expect(load).toContainText(/Disk\s*[\d.]+ (GB|TB)? ?\/ [\d.]+ (GB|TB)/);
  await page.getByRole('button', { name: 'New ticket' }).click();
  // The idea box formats markdown as you type, in the box itself: `# Hello`
  // is a big heading, a ```js block is coloured, and the markdown symbols
  // hide except on the line being edited (here the last one).
  const idea =
    'Add a **greeting** to the README\nlike #1 did, not `#2`\n\n# Hello\n\n- [docs](https://example.com)\n\n```js\nconst greeting = "hi"\n```\n\n<img src="x" onerror="window.__xss = 1">';
  const newTicket = page.getByRole('dialog', { name: 'New ticket' });
  const ideaBox = newTicket.getByRole('textbox', { name: 'Rough idea' });
  await ideaBox.fill(idea);
  await expect(newTicket.getByRole('radio', { name: 'Preview' })).toHaveCount(0);
  const heading = ideaBox.locator('.cm-md-h1');
  await expect(heading).toHaveText('Hello');
  expect(await heading.evaluate((el) => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThan(20);
  await expect(ideaBox.locator('.cm-md-strong', { hasText: 'greeting' })).toBeVisible();
  await expect(ideaBox.locator('.cm-md-code')).toHaveText('#2');
  await expect(ideaBox.locator('.cm-md-lang')).toHaveText('js');
  const code = ideaBox.locator('.cm-md-codeblock');
  await expect(code.locator('.cm-tok-keyword')).toHaveText('const');
  await expect(code.locator('.cm-tok-string')).toHaveText('"hi"');
  const colour = (l: typeof heading) => l.evaluate((el) => getComputedStyle(el).color);
  expect(await colour(code.locator('.cm-tok-keyword'))).not.toBe(await colour(code.locator('.cm-tok-string')));
  await expect(ideaBox).not.toContainText('**');
  await expect(ideaBox).not.toContainText('```');
  await page.getByRole('button', { name: 'Create & start' }).click();
  await expect(page.getByText('Ticket created and started')).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`#/p/${project.id}/board$`));
  await page.locator('.col').getByRole('link', { name: /greeting/ }).click();
  await expect(page).toHaveURL(new RegExp(`#/p/${project.id}/t/\\d+/`));
  const id = Number(/\/t\/(\d+)\//.exec(page.url())![1]);
  await page.getByRole('navigation', { name: 'Ticket sections' }).getByRole('link', { name: /Log/ }).click();
  expect((await ticket(request, id)).issue).toBeGreaterThan(0);
  expect((await ticket(request, id)).idea).toBe(idea); // created with exactly the typed text

  // The agent's messages in the Log tab show as markdown.
  await expect(page.locator('.ev.text strong', { hasText: 'the idea' })).toBeVisible({ timeout: 30_000 });
  await expect(page.locator('.ev.text')).not.toContainText('**');

  // The Idea on the ticket page shows as markdown: line breaks kept, #1
  // linked, links out open a new tab, and no HTML runs.
  await page.getByRole('navigation', { name: 'Ticket sections' }).getByRole('link', { name: /Requirement/ }).click();
  const ideaPanel = page.locator('section.panel').filter({ has: page.getByRole('heading', { name: 'Idea' }) });
  await expect(ideaPanel.locator('strong')).toHaveText('greeting');
  await expect(ideaPanel.locator('p').first().locator('br')).toHaveCount(1);
  await expect(ideaPanel.getByRole('link', { name: '#1' })).toHaveAttribute('href', `#/p/${project.id}/t/1`);
  await expect(ideaPanel.locator('p code')).toHaveText('#2');
  await expect(ideaPanel.getByRole('heading', { name: 'Hello' })).toBeVisible();
  await expect(ideaPanel.locator('pre code')).toHaveText('const greeting = "hi"');
  await expect(ideaPanel.locator('li').getByRole('link', { name: 'docs' })).toHaveAttribute('target', '_blank');
  await expect(ideaPanel).not.toContainText('**');
  await expect(ideaPanel.locator('[onerror]')).toHaveCount(0);
  expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();

  // The header's ID badge copies the ticket ID, not the issue number.
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.getByRole('button', { name: `Copy ticket ID #${id}` }).click();
  await expect(page.getByRole('button', { name: 'Copied' })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(`#${id}`);

  // Round 1: picking "A new file" reveals a follow-up question.
  await page.getByRole('link', { name: /Questions/ }).click();
  await expect(page.getByText('Where should the greeting go?')).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText('Which file name?')).toHaveCount(0);
  await page.getByText('A new file').click();
  await expect(page.getByText('Which file name?')).toBeVisible();
  await page.getByText('Casual').click();
  const submit = page.getByRole('button', { name: 'Submit', exact: true });
  await expect(submit).toBeDisabled();
  // Typed text unlocks Submit before it is saved, and tapping Submit saves it.
  // The answer box is the same live markdown editor: on the line being
  // edited the backticks show, styled as code.
  const fileNameBox = page.getByRole('textbox', { name: 'Which file name?' });
  await fileNameBox.fill('`HELLO.md`');
  await expect(submit).toBeEnabled();
  await expect(fileNameBox.locator('.cm-md-code')).toHaveText('`HELLO.md`');
  expect((await ticket(request, id)).status).toBe('needs_input');
  await submit.click();
  await expect.poll(async () => (await answers(request, id, 1)).filename?.text).toBe('`HELLO.md`');

  // Round 2 (design) arrives once round 1 is submitted.
  await expect(page.getByText('Build it as described?')).toBeVisible({ timeout: 30_000 });

  // Until the build starts, round 1's answers can change: the sheet names
  // what goes, round 2 goes, and the design stage runs again.
  await page.reload();
  await page.locator('details.past', { hasText: 'Round 1' }).locator('summary').click();
  // A submitted typed answer shows as markdown.
  await expect(page.locator('details.past [data-q="filename"] code')).toHaveText('HELLO.md');
  await page.getByRole('button', { name: 'Change answers' }).click();
  const rewind = page.getByRole('dialog', { name: 'Change round 1?' });
  await expect(rewind.getByText('Round 2 · Confirm')).toBeVisible();
  await expect(rewind.getByText('The requirement draft')).toBeVisible();
  await rewind.getByRole('button', { name: 'Change round 1' }).click();
  // Off the edited line the backticks hide; the saved text keeps them.
  await expect(fileNameBox).toHaveText('HELLO.md');
  await expect(fileNameBox.locator('.cm-md-code')).toHaveText('HELLO.md');
  expect((await answers(request, id, 1)).filename?.text).toBe('`HELLO.md`');
  await expect(page.getByText('Build it as described?')).toHaveCount(0);
  expect((await ticket(request, id)).status).toBe('needs_input');
  await submit.click();
  await expect(page.getByText('Build it as described?')).toBeVisible({ timeout: 30_000 });
  await page.getByRole('button', { name: 'Yes, that’s right' }).click();
  await expect(submit).toBeEnabled();
  await submit.click();

  // While the build works, the header counts it; the working list shows it
  // and its row opens the ticket's Log tab. The list has no run controls.
  await page.goto(`/#/p/${project.id}/board`);
  const count = page.getByRole('banner').getByRole('button', { name: '1 working' });
  await expect(count).toBeVisible({ timeout: 30_000 });
  await count.click();
  const list = page.getByRole('dialog', { name: 'Working now' });
  const row = list.getByRole('link', { name: new RegExp(`#${id}\\b`) });
  await expect(row).toContainText('demo');
  await expect(row).toContainText('build');
  await expect(row).toContainText('fake'); // the agent; the fake one has no model or effort
  await expect(list.getByRole('button', { name: /pause|resume|stop|send/i })).toHaveCount(0);
  await row.click();
  await expect(page).toHaveURL(new RegExp(`#/p/${project.id}/t/${id}/log$`));
  await expect(list).toHaveCount(0);

  // The app builds, opens a PR, waits for CI, verifies and marks it ready.
  await expect.poll(async () => (await ticket(request, id)).status, { timeout: 60_000 }).toBe('in_review');
  const t = await ticket(request, id);
  expect(t.title).toBe('Add a greeting');
  expect(t.verifiedSha).toBeTruthy();
  const gh = await github(request);
  expect(gh.pulls[t.pr].draft).toBe(false);
  expect(gh.merges ?? []).toHaveLength(0); // agents never merge

  await page.goto(`/#/p/${project.id}/t/${id}/proof`);
  await expect(page.getByText('Greeting present')).toBeVisible();
  await expect(page.getByRole('img').first()).toHaveJSProperty('complete', true);
  expect(await page.getByRole('img').first().evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0);
  // The report's screenshot shows inline in its table; the one that was never
  // stored shows a placeholder instead of a broken image.
  const inline = page.locator('.report table img');
  await expect(inline).toHaveCount(1);
  await expect(inline).toHaveJSProperty('complete', true);
  expect(await inline.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0);
  await expect(page.locator('.report table').getByText('Screenshot unavailable')).toBeVisible();
  // The verdict comes first and the report right after it. The report shows
  // every attached screenshot, so no screenshot section repeats them, and no
  // image draws outside it.
  await expect(page.locator('.proof > :first-child')).toHaveClass(/verdict/);
  await expect(page.locator('.proof > section:not([aria-label="Merge"])').first().locator('.report')).toBeVisible();
  await expect(page.getByRole('heading', { name: /screenshots/i })).toHaveCount(0);
  await expect(page.locator('.proof .gallery')).toHaveCount(0);
  await expect(page.locator('.proof img')).toHaveCount(1);
  // An attached file the report doesn't show (an older proof's HTML report)
  // is a named link under Other files, and opens as plain text.
  await expect(page.getByRole('heading', { name: 'Other files' })).toBeVisible();
  const other = page.getByRole('link', { name: '1-report.html' });
  await expect(other).toHaveAttribute('target', '_blank');
  const [tab] = await Promise.all([page.waitForEvent('popup'), other.click()]);
  await expect(tab.locator('body')).toContainText('<h1>Report</h1>');
  await tab.close();
  await page.screenshot({ path: 'test-results/proof.png', fullPage: true });
  await page.locator('.report table').getByRole('button', { name: 'Zoom screenshot' }).click();
  await expect(page.getByRole('img', { name: 'Screenshot enlarged' })).toBeVisible();
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('img', { name: 'Screenshot enlarged' })).toHaveCount(0);
  await expect(page.getByText('Greeting present')).toBeVisible();
  // The PR's proof comment stays text-only and links to the Proof tab.
  const comment = ((await github(request)).comments ?? []).map((c: { body: string }) => c.body).join('\n');
  expect(comment).toContain(`/#/p/${project.id}/t/${id}/proof`);
  expect(comment).not.toContain('![');

  // Merge… and Request changes… stay on screen while the report scrolls: on a
  // phone just above the floating nav (which stays whole), on a desktop near the
  // window's bottom edge. Scrolled to the end, the bar settles after the report,
  // so the last line of the page is not under it.
  const bar = page.getByRole('region', { name: 'Merge' });
  const scrollTo = (where: 'middle' | 'end') =>
    page.evaluate((w) => {
      const max = document.documentElement.scrollHeight - innerHeight;
      if (max < 200) throw new Error(`the proof page is too short to scroll (${max}px)`);
      scrollTo(0, w === 'middle' ? max / 2 : max);
    }, where);
  const box = async (l: Locator) => (await l.boundingBox())!;
  const phone = page.viewportSize()!;
  for (const size of [null, { width: 1200, height: 800 }]) {
    if (size) await page.setViewportSize(size);
    const vh = page.viewportSize()!.height;
    await scrollTo('middle');
    await expect(bar.getByRole('button', { name: 'Merge…' })).toBeInViewport({ ratio: 1 });
    await expect(bar.getByRole('button', { name: 'Request changes…' })).toBeInViewport({ ratio: 1 });
    const b = await box(bar);
    const nav = page.locator('nav.bottomnav');
    if (await nav.isVisible()) {
      const n = await box(nav);
      expect(n.y + n.height).toBeLessThanOrEqual(vh);
      expect(b.y + b.height).toBeLessThanOrEqual(n.y);
    } else {
      expect(b.y + b.height).toBeLessThanOrEqual(vh);
      expect(b.y + b.height).toBeGreaterThan(vh - 24);
    }
    await page.screenshot({ path: `test-results/proof-bar-${size ? 'desktop' : 'phone'}.png` });
    await scrollTo('end');
    const last = await box(page.locator('.proof .files li').last());
    expect(last.y + last.height).toBeLessThanOrEqual((await box(bar)).y);
    await expect(page.locator('.proof .files li').last()).toBeInViewport({ ratio: 1 });
  }
  await page.setViewportSize(phone);
  // From mid-report, Request changes… opens its sheet as before.
  await scrollTo('middle');
  await bar.getByRole('button', { name: 'Request changes…' }).click();
  const changes = page.getByRole('dialog', { name: 'Request changes' });
  await expect(changes).toBeVisible();
  await changes.getByRole('button', { name: 'Close' }).click();
  await expect(changes).toHaveCount(0);

  // The PR tab keeps its Merge… button and checks list.
  await page.goto(`/#/p/${project.id}/t/${id}/pr`);
  await expect(page.getByRole('button', { name: 'Merge…' })).toBeEnabled();

  // The user merges right from the Proof tab, scrolled mid-report, and stays on the ticket.
  await page.goto(`/#/p/${project.id}/t/${id}/proof`);
  await expect(page.getByText('Greeting present')).toBeVisible();
  await scrollTo('middle');
  const mergeBox = page.getByRole('region', { name: 'Merge' });
  await expect(mergeBox.getByTitle(/^CI /)).toBeVisible();
  await mergeBox.getByRole('button', { name: 'Merge…' }).click();
  await expect(page.getByRole('dialog', { name: `Merge #${t.pr}?` })).toBeVisible();
  await page.getByRole('button', { name: 'Merge pull request' }).click();
  await expect.poll(async () => (await github(request)).merges?.length ?? 0).toBe(1);
  await expect.poll(async () => (await ticket(request, id)).status).toBe('done');
  await expect(page).toHaveURL(new RegExp(`/t/${id}/proof$`));
  await expect(page.getByRole('button', { name: 'Merge…' })).toHaveCount(0);
  // Once the ticket is not In review, the Proof tab has no bar.
  await expect(mergeBox).toHaveCount(0);
});

test('the Skills tab of Settings shows the built-in skills read-only, and the API refuses edits', async ({ page, request }) => {
  await page.goto(`/#/login?token=${token}`);
  await page.goto('/#/settings');
  await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Skills' }).click();
  await expect(page).toHaveURL(/#\/settings\/skills$/);
  await expect(page.getByRole('button', { name: 'Run benchmark' })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Imported skills' }).getByRole('button', { name: 'Add' })).toBeVisible();
  await expect(page.getByText('The built-in skills of this app version.')).toBeVisible();
  const skill = page.getByRole('link', { name: /todo-comments/ });
  await expect(skill).toBeVisible();
  await expect(page.getByRole('button', { name: /^Remove/ })).toHaveCount(0);
  await skill.click();
  await expect(page).toHaveURL(/#\/settings\/skills\/todo-comments$/);
  await expect(page.getByLabel('Contents of SKILL.md')).toContainText('name: todo-comments');
  await expect(page.getByRole('textbox')).toHaveCount(0);
  await expect(page.getByRole('button', { name: /commit/i })).toHaveCount(0);
  const del = await request.delete('/api/skills/todo-comments', { headers });
  expect(del.status()).toBe(409);
  const put = await request.put('/api/skills/todo-comments/files/SKILL.md', { headers, data: { content: 'x' } });
  expect(put.status()).toBe(409);
  const entries = (await (await request.get('/api/skills', { headers })).json()) as { kind: string; name: string; files: string[] }[];
  const skills = entries.filter((s) => s.kind === 'skill').map((s) => s.name);
  expect(skills).toContain('todo-comments');
  // Only skills/ is listed: not agents/, nor folders at the root like docs/.
  expect(skills).not.toContain('agents');
  expect(skills).not.toContain('docs');
  // The built-in agent config ships subagents, but no AGENTS.md and no commands.
  const part = (kind: string) => entries.find((s) => s.kind === kind)!;
  expect(part('agents').files).toContain('worker.md');
  expect(part('instructions').files).toEqual([]);
  expect(part('commands').files).toEqual([]);
  // Old links to Skills open the same thing inside Settings.
  const current = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Skills' });
  await page.goto('/#/skills/todo-comments');
  await expect(page.getByLabel('Contents of SKILL.md')).toContainText('name: todo-comments');
  await expect(current).toHaveAttribute('aria-current', 'page');
  await page.goto('/#/skills/~agents/worker.md');
  await expect(page.getByLabel('Contents of worker.md')).toContainText('name: worker');
  await page.goto('/#/skills');
  await expect(current).toHaveAttribute('aria-current', 'page');
  await page.getByRole('link', { name: /Subagents/ }).click();
  await expect(page.getByLabel('Contents of acceptance-tester.md')).toContainText('name: acceptance-tester');
  const worker = await request.get('/api/skills/Subagents/files/worker.md?kind=agents', { headers });
  expect(((await worker.json()) as { content: string }).content).toContain('name: worker');
});

test("won't do closes a ticket and its issue, and Reopen brings it back", async ({ page, request }) => {
  await page.goto(`/#/login?token=${token}`);
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  let project = projects.find((p) => p.repo === 'e2e/demo');
  if (!project) project = await (await request.post('/api/projects', { headers, data: { repo: 'e2e/demo', agent: 'fake' } })).json();
  const created = await (await request.post(`/api/projects/${project!.id}/tickets`, { headers, data: { idea: 'Translate the README', agent: 'fake' } })).json();
  const id: number = created.id;
  expect(created.issue).toBeGreaterThan(0);

  await page.goto(`/#/p/${project!.id}/t/${id}/requirement`);
  // Won't do looks like a button: a visible border and an icon, not bare text.
  const wontDo = page.getByRole('button', { name: "Won't do", exact: true });
  await expect(wontDo.locator('svg')).toBeVisible();
  expect(await wontDo.evaluate((el) => getComputedStyle(el).borderTopColor)).not.toBe('rgba(0, 0, 0, 0)');
  // Cancelling changes nothing.
  await wontDo.click();
  const sheet = page.getByRole('dialog', { name: "Close as won't do" });
  await expect(sheet.getByText('Reason (optional)')).toBeVisible();
  await sheet.getByRole('button', { name: 'Cancel' }).click();
  expect((await ticket(request, id)).status).toBe('backlog');

  await page.getByRole('button', { name: "Won't do", exact: true }).click();
  await sheet.getByRole('textbox').fill('Nobody reads translations');
  await sheet.getByRole('button', { name: "Close as won't do" }).click();
  await expect.poll(async () => (await ticket(request, id)).status).toBe('done');
  await expect(page.locator('.badge', { hasText: "won't do" })).toBeVisible();
  await expect(page.getByText('Nobody reads translations')).toBeVisible();
  await expect(page.getByRole('button', { name: "Won't do", exact: true })).toHaveCount(0);

  const gh = await github(request);
  expect(gh.issues[created.issue].state).toBe('closed');
  expect(gh.issues[created.issue].state_reason).toBe('not_planned');
  expect(gh.comments.some((c: { issue: number; body: string }) => c.issue === created.issue && c.body.includes('Nobody reads translations'))).toBe(true);

  await page.goto(`/#/p/${project!.id}/board`);
  await expect(page.getByRole('link', { name: /Translate the README/ }).getByText("won't do")).toBeAttached();

  await page.goto(`/#/p/${project!.id}/t/${id}/requirement`);
  await page.getByRole('button', { name: 'Reopen', exact: true }).click();
  await expect.poll(async () => (await ticket(request, id)).status).toBe('backlog');
  const t = await ticket(request, id);
  expect(t.stage).toBe('explore');
  expect(t.wontDoAt).toBeUndefined();
  expect((await github(request)).issues[created.issue].state).toBe('open');

  // Reopened, it is on the Backlog tab and no longer on the board.
  await page.getByRole('link', { name: 'Backlog', exact: true }).first().click();
  await expect(page).toHaveURL(new RegExp(`#/p/${project!.id}/backlog$`));
  await expect(page.getByRole('link', { name: /Translate the README/ })).toBeVisible();
  await page.goto(`/#/p/${project!.id}/board`);
  await expect(page.getByRole('region', { name: 'Needs input' }).getByText('Loading…')).toHaveCount(0);
  await expect(page.getByRole('link', { name: /Translate the README/ })).toHaveCount(0);
});

test('a ticket in a planned wait shows its progress, and Continue now and Stop work', async ({ page, request }) => {
  await page.goto(`/#/login?token=${token}`);
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  let project = projects.find((p) => p.repo === 'e2e/demo');
  if (!project) project = await (await request.post('/api/projects', { headers, data: { repo: 'e2e/demo', agent: 'fake' } })).json();
  // The marker makes the fake agent play e2e/agents/songs.json.
  const { id } = await (await request.post(`/api/projects/${project!.id}/tickets`, { headers, data: { idea: 'Tag every song\n\n[script:songs]', agent: 'fake' } })).json();
  await request.post(`/api/tickets/${id}/start`, { headers });
  const runs = async () => (await (await request.get(`/api/tickets/${id}`, { headers })).json()).runs.length;
  await expect.poll(async () => (await ticket(request, id)).inPlannedWait).toBe(true);

  const progress = /^300 of 2,000 songs done, continues tomorrow \d\d:\d\d/;
  await page.goto(`/#/p/${project!.id}/board`);
  const card = page.locator(`[data-ticket="${id}"]`);
  await expect(card.getByText(progress)).toBeAttached();
  await expect(card.getByText('The daily quota of the music API is used up.')).toBeAttached();

  await page.goto(`/#/p/${project!.id}/t/${id}/log`);
  await expect(page.getByText(progress)).toBeVisible();
  await expect(page.getByText('The daily quota of the music API is used up.', { exact: true }).first()).toBeVisible();
  await expect(page.getByText('Go on with song 301.').first()).toBeVisible();

  // The next run asks to wait again.
  expect(await runs()).toBe(1);
  await page.getByRole('button', { name: 'Continue now', exact: true }).click();
  await expect.poll(runs).toBe(2);
  await expect.poll(async () => (await ticket(request, id)).inPlannedWait).toBe(true);

  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  await expect.poll(async () => (await ticket(request, id)).status).toBe('backlog');
  await expect(page.getByRole('button', { name: 'Continue now', exact: true })).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Handover note' })).toBeVisible();
  await request.delete(`/api/tickets/${id}`, { headers });
});

test('the Backlog tab holds the tickets not started, and the board the rest', async ({ page, request }) => {
  // Its own project, so the backlog starts out empty.
  const project = await (await request.post('/api/projects', { headers, data: { repo: 'e2e/other', agent: 'fake' } })).json();
  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/backlog`);
  await expect(page.getByText('The backlog is empty.')).toBeVisible();

  // New ticket opens the same form here and on the board.
  await page.getByRole('button', { name: 'New ticket' }).click();
  const sheet = page.getByRole('dialog', { name: 'New ticket' });
  await sheet.getByRole('textbox', { name: 'Rough idea' }).fill('Water the plants');
  await sheet.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(sheet).toBeHidden();
  const card = page.getByRole('link', { name: /Water the plants/ });
  await expect(card).toBeVisible();

  // The board has seven columns, none for the backlog, and not this ticket.
  const pill = page.getByRole('navigation', { name: 'Main' }).last();
  const openBacklog = async () => {
    await pill.getByRole('button', { name: /^More/ }).click();
    await page.getByRole('dialog', { name: 'More' }).getByRole('link', { name: 'Backlog' }).click();
  };
  await pill.getByRole('link', { name: 'Board' }).click();
  await expect(page.locator('.col h2')).toHaveText(['Needs input', 'Ready', 'Working', 'Waiting', 'In review', 'Done', 'Failed']);
  await expect(page.locator('.col').getByText('Loading…')).toHaveCount(0);
  await expect(card).toHaveCount(0);
  await page.getByRole('button', { name: 'New ticket' }).click();
  await expect(sheet.getByRole('textbox', { name: 'Rough idea' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(sheet).toBeHidden();

  // Its back link leads to the Backlog tab. Started elsewhere, it leaves that tab without a reload.
  await openBacklog();
  await card.click();
  const id = Number(/\/t\/(\d+)/.exec(page.url())![1]);
  await page.locator('a.back').click();
  await expect(page).toHaveURL(/\/backlog$/);
  await expect(card).toBeVisible();
  await request.post(`/api/tickets/${id}/start`, { headers });
  await expect(card).toHaveCount(0);
  await pill.getByRole('link', { name: 'Board' }).click();
  await expect(card).toBeAttached();

  // One stopped while its first run works is back on the Backlog tab, and not on the board.
  const stopped = await (await request.post(`/api/projects/${project.id}/tickets`, { headers, data: { idea: 'Feed the cat', agent: 'fake' } })).json();
  await request.post(`/api/tickets/${stopped.id}/start`, { headers });
  // Stop is refused until the run is there, and the fake run takes only 0.3 seconds: ask often.
  await expect.poll(async () => (await request.post(`/api/tickets/${stopped.id}/stop`, { headers })).ok(), { intervals: [20] }).toBe(true);
  await expect.poll(async () => (await ticket(request, stopped.id)).status).toBe('backlog');
  const cat = page.getByRole('link', { name: /Feed the cat/ });
  await expect(cat).toHaveCount(0);
  await openBacklog();
  await expect(cat).toBeVisible();
  await expect(card).toHaveCount(0);

  // An old link to the GitHub tab opens the board.
  await page.goto(`/#/p/${project.id}/github`);
  await expect(page.locator('.col')).toHaveCount(7);
  await expect(pill.getByRole('link', { name: 'Board' })).toHaveAttribute('aria-current', 'page');
  await request.delete(`/api/projects/${project.id}`, { headers });
});

// The phone shows one column at a time; the desktop window is too narrow for all seven.
for (const [device, viewport] of [
  ['a phone', { width: 390, height: 800 }],
  ['a narrow desktop window', { width: 1000, height: 700 }],
] as const) {
  test(`on ${device}, creating a ticket never leaves the board or the backlog`, async ({ page, request }) => {
    await page.setViewportSize(viewport);
    const project = await (await request.post('/api/projects', { headers, data: { repo: 'e2e/other', agent: 'fake' } })).json();
    // The fake run is over in a moment, so the test says which column holds the newest ticket.
    let column = 'ready';
    await page.route(`**/api/projects/${project.id}/board`, async (route) => {
      const board = await (await request.get(`/api/projects/${project.id}/board`, { headers })).json();
      const started = Object.entries(board.columns as Record<string, { id: number }[]>)
        .filter(([status]) => status !== 'backlog')
        .flatMap(([, tickets]) => tickets)
        .sort((a, b) => b.id - a.id);
      for (const status of Object.keys(board.columns)) if (status !== 'backlog') board.columns[status] = [];
      board.columns[column] = started.slice(0, 1);
      board.columns.done = [...(board.columns.done ?? []), ...started.slice(1)];
      await route.fulfill({ json: board });
    });
    const moveTo = async (status: string) => {
      column = status;
      // Any change in the project makes the board load again.
      await request.post(`/api/projects/${project.id}/tickets`, { headers, data: { idea: 'Something else', agent: 'fake' } });
      await expect(page.locator(`.col[data-status="${status}"] [data-ticket]`)).toHaveCount(1);
    };
    const sheet = page.getByRole('dialog', { name: 'New ticket' });
    const create = async (idea: string, button: string) => {
      await page.getByRole('button', { name: 'New ticket' }).click();
      await sheet.getByRole('textbox', { name: 'Rough idea' }).fill(idea);
      await sheet.getByRole('button', { name: button, exact: true }).click();
    };
    const card = (idea: string) => page.getByRole('link', { name: new RegExp(idea) });
    const columns = page.locator('.columns');
    const scrollLeft = () => columns.evaluate((el) => el.scrollLeft);
    const showLastColumn = async () => {
      await columns.evaluate((el) => el.scrollTo({ left: el.scrollWidth, behavior: 'instant' }));
      await expect(page.getByRole('region', { name: 'Failed' })).toBeInViewport({ ratio: 0.5 });
    };
    const onBoard = new RegExp(`#/p/${project.id}/board$`);
    const onBacklog = new RegExp(`#/p/${project.id}/backlog$`);

    await page.goto(`/#/login?token=${token}`);
    await page.goto(`/#/p/${project.id}/board`);
    await expect(page.locator('.col').getByText('Loading…')).toHaveCount(0);

    // Create on the board: a message, and nothing moves.
    await showLastColumn();
    const before = await scrollLeft();
    await create('Water the plants', 'Create');
    await expect(sheet).toBeHidden();
    await expect(page.getByText('Ticket created in backlog')).toBeVisible();
    await expect(page).toHaveURL(onBoard);
    expect(await scrollLeft()).toBe(before);

    // Create & start on the board: the new card comes into view, and stays there when it moves on.
    await create('Feed the cat', 'Create & start');
    await expect(sheet).toBeHidden();
    await expect(page.getByText('Ticket created and started')).toBeVisible();
    await expect(page).toHaveURL(onBoard);
    await expect(card('Feed the cat')).toBeInViewport({ ratio: 1 });
    await moveTo('in_review'); // far enough from Ready to be out of view, unlike Working on the desktop
    await expect(card('Feed the cat')).toBeInViewport({ ratio: 1 });

    // Once the user has touched the board, it stays where they left it.
    column = 'ready';
    await create('Walk the dog', 'Create & start');
    await expect(card('Walk the dog')).toBeInViewport({ ratio: 1 });
    await page.getByRole('heading', { name: 'Ready' }).click();
    await showLastColumn();
    const left = await scrollLeft();
    await moveTo('working');
    await page.waitForTimeout(500); // longer than a scroll takes to begin
    expect(await scrollLeft()).toBe(left);

    // Creating fails: the form keeps its text and nothing moves.
    const tickets = `**/api/projects/${project.id}/tickets`;
    await page.route(tickets, (route) => route.fulfill({ status: 500, json: { error: 'GitHub is down' } }));
    await create('Mow the lawn', 'Create & start');
    await expect(page.getByText('GitHub is down')).toBeVisible();
    await expect(sheet.getByRole('textbox', { name: 'Rough idea' })).toHaveText('Mow the lawn');
    await expect(page).toHaveURL(onBoard);
    await page.unroute(tickets);

    // Create on the Backlog tab stays there, with the ticket in the list.
    await page.goto(`/#/p/${project.id}/backlog`);
    await create('Sweep the floor', 'Create');
    await expect(sheet).toBeHidden();
    await expect(page.getByText('Ticket created in backlog')).toBeVisible();
    await expect(card('Sweep the floor')).toBeVisible();
    await expect(page).toHaveURL(onBacklog);

    // Create & start there opens the board on the new card, even with other columns before it.
    column = 'failed';
    await create('Paint the fence', 'Create & start');
    await expect(page.getByText('Ticket created and started')).toBeVisible();
    await expect(page).toHaveURL(onBoard);
    await expect(card('Paint the fence')).toBeInViewport({ ratio: 1 });
    await request.delete(`/api/projects/${project.id}`, { headers });
  });
}

// A rename on GitHub, which sends the old name on to the new one: tickets
// carry on, and the project takes the new name on the page that is open.
test('a project follows its repository to a new name', async ({ page, request }) => {
  const project = await (await request.post('/api/projects', { headers, data: { repo: 'e2e/other', agent: 'fake' } })).json();
  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/board`);
  await expect(page.getByRole('banner').getByRole('button', { name: /^other/ })).toBeVisible();
  await page.goto('/#/settings/project');
  await expect(page.getByText('e2e/other · the project open now')).toBeVisible();
  await page.getByLabel('Run time limit (minutes)').fill('77'); // not saved

  expect((await request.post(`${GH}/_control/rename`, { data: { repo: 'e2e/other', name: 'renamed' } })).ok()).toBeTruthy();
  const repo = async () => (await (await request.get(`${GH}/_control/state`)).json())['e2e/renamed'];
  const add = async (idea: string) => await (await request.post(`/api/projects/${project.id}/tickets`, { headers, data: { idea, agent: 'fake' } })).json();
  const early = await add('Made before the app noticed');
  expect((await repo()).issues[early.issue].title).toBe('Made before the app noticed');

  // The app looks every 5 minutes, and at once when the CI watch changed.
  expect((await request.patch(`/api/projects/${project.id}`, { headers, data: { ciWatch: false } })).ok()).toBeTruthy();
  await expect(page.getByRole('banner').getByRole('button', { name: /^renamed/ })).toBeVisible();
  await expect(page.locator('main h2').first()).toHaveText('renamed');
  await expect(page.getByText('e2e/renamed · the project open now')).toBeVisible();
  await expect(page.getByLabel('Run time limit (minutes)')).toHaveValue('77');

  await page.goto(`/#/p/${project.id}/t/${early.id}`);
  await expect(page.getByRole('link', { name: `issue #${early.issue}` })).toHaveAttribute('href', `https://github.com/e2e/renamed/issues/${early.issue}`);
  const late = await add('Made after it');
  expect((await repo()).issues[late.issue].title).toBe('Made after it');
  expect((await request.delete(`/api/projects/${project.id}`, { headers })).ok()).toBeTruthy();
});

// Runs after the tests above, which add the e2e/demo project.
test('images go on a ticket and stay on the board', async ({ page, request }) => {
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo')!;
  const png = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
    'base64',
  );
  const file = (name: string) => ({ name, mimeType: 'image/png', buffer: png });

  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/board`);
  await page.getByRole('button', { name: 'New ticket' }).click();
  const sheet = page.getByRole('dialog', { name: 'New ticket' });
  await sheet.getByRole('textbox', { name: 'Rough idea' }).fill('The logo is blurry, see image 2');
  await sheet.locator('input[type=file]').setInputFiles([file('a.png'), file('b.png')]);
  await expect(sheet.getByRole('list', { name: 'Images' }).getByRole('listitem')).toHaveCount(2);
  await sheet.locator('input[type=file]').setInputFiles({ name: 'doc.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.7') });
  await expect(sheet.getByText('Only images (JPEG, PNG, WebP, GIF) can be attached.')).toBeVisible();
  await expect(sheet.getByText('Uploading…')).toHaveCount(0);
  await sheet.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(sheet).toBeHidden();

  const board = (await (await request.get(`/api/projects/${project.id}/board`, { headers })).json()).columns.backlog as { id: number; title: string }[];
  const id = board.find((t) => t.title.startsWith('The logo is blurry'))!.id;
  await page.goto(`/#/p/${project.id}/t/${id}/requirement`);
  // The pickers, Links and Images are tucked away; a summary line says what's set.
  const panel = page.getByRole('region', { name: 'Images' });
  await expect(page.getByRole('button', { name: /2 images/ })).toBeVisible();
  await expect(panel).toHaveCount(0);
  await expect(page.getByRole('region', { name: 'Linked tickets' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Delete' })).toBeVisible();

  // Pasting an image adds it while Images is hidden.
  await page.evaluate((b64) => {
    const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
    const dt = new DataTransfer();
    dt.items.add(new File([bytes], 'pasted.png', { type: 'image/png' }));
    document.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
  }, png.toString('base64'));
  await expect(page.getByRole('button', { name: /3 images/ })).toBeVisible();

  await page.getByRole('button', { name: /3 images/ }).click();
  await expect(panel.getByRole('img')).toHaveCount(3);
  await panel.locator('input[type=file]').setInputFiles(file('c.png'));
  await expect(panel.getByRole('img', { name: 'Image 4' })).toBeVisible();
  page.once('dialog', (d) => d.accept());
  await panel.getByRole('button', { name: 'Remove image 2' }).click();
  await expect(panel.getByRole('img')).toHaveCount(3);
  await expect(panel.getByRole('img', { name: 'Image 4' })).toBeVisible();

  // Opening the ticket again shows them hidden again.
  await page.goto(`/#/p/${project.id}/board`);
  await page.goto(`/#/p/${project.id}/t/${id}/requirement`);
  await expect(page.getByRole('button', { name: /3 images/ })).toBeVisible();
  await expect(panel).toHaveCount(0);

  // Over the API the server enforces the type itself.
  const pdf = await request.post(`/api/tickets/${id}/images`, {
    headers,
    multipart: { file: { name: 'x.png', mimeType: 'image/png', buffer: Buffer.from('%PDF-1.7 not a png') } },
  });
  expect(pdf.status()).toBe(400);
  expect((await pdf.json()).error).toContain('only images');

  // The issue only counts the images.
  const issueNo = (await ticket(request, id)).issue;
  await expect.poll(async () => (await github(request)).issues[issueNo].body as string).toContain('_3 images attached on the board._');
  const body: string = (await github(request)).issues[issueNo].body;
  expect(body).not.toContain('/api/artifacts');
});

// The Model picker: where the run goes, then that platform's models, each
// platform named once; switching platform keeps a model both platforms offer.
test('the Model picker picks where a run goes, then its model', async ({ page, request }) => {
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo')!;
  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/board`);
  await page.getByRole('button', { name: 'New ticket' }).click();
  const sheet = page.getByRole('dialog', { name: 'New ticket' });
  const runsOn = sheet.getByRole('radiogroup', { name: 'Runs on' });
  const models = sheet.getByRole('radiogroup', { name: 'Model' });
  const efforts = sheet.getByRole('radiogroup', { name: 'Effort' });
  await expect(runsOn.getByRole('radio')).toHaveText(['Claude', 'ChatGPT plan', 'OpenRouter']);

  await runsOn.getByRole('radio', { name: 'ChatGPT plan' }).click();
  await expect(runsOn.getByRole('radio', { name: 'ChatGPT plan' })).toHaveAttribute('aria-checked', 'true');
  await expect(sheet.getByText("Pi on your ChatGPT accounts' included usage")).toBeVisible();
  await expect(models.getByRole('radio')).toHaveText(['gpt-6.2-sol', 'gpt-6.2-astra', 'gpt-5.5']);
  await expect(efforts.getByRole('radio')).toHaveText(['off', 'low', 'medium', 'high', 'xhigh']);
  // On a phone every control keeps its visible label.
  for (const label of ['Runs on', 'Model', 'Effort']) await expect(sheet.getByText(label, { exact: true })).toBeVisible();

  await models.getByRole('radio', { name: 'gpt-5.5', exact: true }).click();
  await runsOn.getByRole('radio', { name: 'OpenRouter' }).click();
  await expect(models.getByRole('radio', { name: 'gpt-5.5', exact: true })).toHaveAttribute('aria-checked', 'true');
  await expect(models.getByRole('radio')).toHaveText(['claude-sonnet-latest', 'deepseek-v4.1-flash', 'gpt-5.5', 'gemini-3-pro']);
  await expect(sheet.getByText('Pi, billed per token, counts toward spend caps')).toBeVisible();

  await runsOn.getByRole('radio', { name: 'ChatGPT plan' }).click();
  await expect(models.getByRole('radio', { name: 'gpt-5.5', exact: true })).toHaveAttribute('aria-checked', 'true');
  await efforts.getByRole('radio', { name: 'high', exact: true }).click();
  await sheet.getByRole('textbox', { name: 'Rough idea' }).fill('Run this one on the ChatGPT plan');
  await sheet.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(sheet).toBeHidden();

  const backlog = (await (await request.get(`/api/projects/${project.id}/board`, { headers })).json()).columns.backlog as { id: number; title: string }[];
  const id = backlog.find((t) => t.title.startsWith('Run this one on the ChatGPT plan'))!.id;
  const created = await ticket(request, id);
  expect({ agent: created.agent, model: created.model, effort: created.effort }).toEqual({ agent: 'pi', model: 'chatgpt/gpt-5.5', effort: 'high' });
  expect((await request.delete(`/api/tickets/${id}`, { headers })).ok()).toBeTruthy();
});

test('on a phone, the live markdown editor keeps the typed text in order', async ({ page, request }) => {
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo')!;
  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/board`);
  await page.getByRole('button', { name: 'New ticket' }).click();
  const sheet = page.getByRole('dialog', { name: 'New ticket' });
  const box = sheet.getByRole('textbox', { name: 'Rough idea' });
  // Tap, then type key by key straight away, as on a phone keyboard. Each
  // Enter moves the caret to a new line, so the markdown symbols of the line
  // left behind hide; the text has to stay where it was typed. (CodeMirror
  // applies an Enter on Android one frame later, so it is held a little.)
  await box.tap();
  const lines = ['# Hello', 'Some **bold** text', '```js', 'const a = "b"', '```'];
  for (const [i, line] of lines.entries()) {
    if (i) await page.keyboard.press('Enter', { delay: 150 });
    await page.keyboard.type(line, { delay: 60 });
  }
  await expect(box.locator('.cm-md-h1')).toHaveText('Hello');
  await expect(box.locator('.cm-md-strong')).toHaveText('bold');
  await expect(box.locator('.cm-tok-keyword')).toHaveText('const');
  const created = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith(`/api/projects/${project.id}/tickets`));
  await sheet.getByRole('button', { name: 'Create', exact: true }).click();
  const { id } = (await (await created).json()) as { id: number };
  expect((await ticket(request, id)).idea).toBe(lines.join('\n'));
  expect((await request.delete(`/api/tickets/${id}`, { headers })).ok()).toBeTruthy();
});

test('on a phone, an empty markdown box with a wrapping placeholder has one one-line caret', async ({ page, request }) => {
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo')!;
  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/board`);
  await page.getByRole('button', { name: 'New ticket' }).click();
  const box = page.getByRole('dialog', { name: 'New ticket' }).getByRole('textbox', { name: 'Rough idea' });
  const placeholder = box.locator('.cm-placeholder');
  await box.tap();
  await expect(placeholder).toHaveText('What should change, and why? The agent will ask what it needs. Markdown works.');
  // The browser draws its own caret as tall as the box beside it. Laid out
  // inline, the wrapped placeholder is one fragment per line, so the caret
  // beside its first fragment is one line tall; as an inline-block it was one
  // tall box, and the caret ran through every line of it.
  const layout = await placeholder.evaluate((el) => {
    const style = getComputedStyle(el);
    const rects = [...el.getClientRects()].map((r) => ({ left: r.left, top: r.top, height: r.height }));
    return { display: style.display, color: style.color, muted: style.getPropertyValue('--muted'), rects, line: parseFloat(getComputedStyle(el.closest('.cm-line')!).lineHeight) };
  });
  expect(layout.display).toBe('inline');
  expect(layout.rects.length).toBeGreaterThan(1);
  for (const r of layout.rects) expect(r.height).toBeLessThan(layout.line * 1.5);
  // Its colour is still the muted ink.
  const muted = await page.evaluate((v) => {
    const probe = document.createElement('span');
    probe.style.color = v;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, layout.muted);
  expect(layout.color).toBe(muted);
  // Typed text starts where the placeholder (and the caret) was; clearing the
  // box brings the placeholder back.
  await page.keyboard.type('Hi');
  await expect(placeholder).toHaveCount(0);
  const text = await box.locator('.cm-line').first().evaluate((el) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const r = range.getClientRects()[0];
    return { left: r.left, top: r.top };
  });
  expect(Math.abs(text.left - layout.rects[0].left)).toBeLessThan(2);
  expect(Math.abs(text.top - layout.rects[0].top)).toBeLessThan(4);
  await page.keyboard.press('Backspace');
  await page.keyboard.press('Backspace');
  await expect(placeholder).toBeVisible();
});

// Runs after the first test, which leaves the "Add a greeting" ticket in Done.
// Runs after the tests above, which add the e2e/demo project.
test('a Manager draft is created with Create or Create & start', async ({ page, request }) => {
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo')!;
  // The fake Manager (e2e/agents/manager.json) drafts one ticket per reply.
  const conv = (await (await request.post(`/api/projects/${project.id}/manager`, { headers, data: { text: 'Make a ticket to fix the flaky e2e test' } })).json()) as { id: number };

  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/manager/${conv.id}`);
  const cards = page.getByRole('article', { name: 'Ticket draft' });
  await expect(cards).toHaveCount(1, { timeout: 30_000 });
  const first = cards.first();
  await expect(first.getByRole('button')).toHaveText(['Create', 'Create & start']);
  await expect(first.getByRole('button', { name: 'Create & start' })).toHaveClass(/primary/);
  await expect(first.getByRole('button', { name: 'Create', exact: true })).not.toHaveClass(/primary/);
  await expect(first.getByText(/Starts right away|Goes to Backlog/)).toHaveCount(0);

  // Create files it in Backlog; the card links the ticket and its buttons go.
  await first.getByRole('button', { name: 'Create', exact: true }).click();
  const backlogLink = first.getByRole('link', { name: /^#\d+$/ });
  await expect(backlogLink).toBeVisible();
  await expect(first.getByRole('button')).toHaveCount(0);
  const backlogId = Number((await backlogLink.textContent())!.slice(1));
  expect((await ticket(request, backlogId)).status).toBe('backlog');

  // A second reply drafts again; Create & start puts that one in Ready, and
  // the panel stays on the conversation, over the screen it was opened on.
  await expect(page.getByLabel('The Manager is answering')).toHaveCount(0, { timeout: 30_000 });
  await page.getByRole('textbox', { name: 'Message the Manager' }).fill('And one more');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(cards).toHaveCount(2, { timeout: 30_000 });
  const second = cards.nth(1);
  await second.getByRole('button', { name: 'Create & start' }).click();
  const startedLink = second.getByRole('link', { name: /^#\d+$/ });
  await expect(startedLink).toBeVisible();
  await expect(page).toHaveURL(/\/board$/);
  const startedId = Number((await startedLink.textContent())!.slice(1));
  expect(startedId).not.toBe(backlogId);
  expect((await ticket(request, startedId)).status).not.toBe('backlog');

  // Tapping again (here through the API, as a second device would) returns the same ticket.
  const drafts = (await (await request.get(`/api/manager/${conv.id}`, { headers })).json()).drafts as { id: number; ticketId: number }[];
  const again = await (await request.post(`/api/manager/${conv.id}/drafts/${drafts[1].id}/create`, { headers, data: { start: false } })).json();
  expect(again.ticketId).toBe(startedId);
  expect((await ticket(request, startedId)).status).not.toBe('backlog');
});

test.describe('messages show as sent at once', () => {
  const bubble = (page: Page, text: string) => page.locator('.user, .unsent').filter({ hasText: text });
  const box = (page: Page) => page.getByRole('textbox', { name: 'Message the Manager' });
  const idle = (page: Page) => expect(page.getByLabel('The Manager is answering')).toHaveCount(0, { timeout: 30_000 });
  const CLOCK = /\d\d?:\d\d/;
  /** Reloads and opens the panel again, which a phone starts without. */
  const reopen = async (page: Page) => {
    await page.reload();
    await page.getByRole('button', { name: 'Manager', exact: true }).click();
  };

  async function demo(request: APIRequestContext) {
    const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
    const known = projects.find((p) => p.repo === 'e2e/demo');
    return known ?? ((await (await request.post('/api/projects', { headers, data: { repo: 'e2e/demo' } })).json()) as { id: number });
  }

  async function conversation(request: APIRequestContext, projectId: number, text: string) {
    return (await (await request.post(`/api/projects/${projectId}/manager`, { headers, data: { text } })).json()) as { id: number };
  }

  /** The texts of the user's messages the server has in a conversation. */
  async function logged(request: APIRequestContext, id: number) {
    const { events } = (await (await request.get(`/api/manager/${id}`, { headers })).json()) as { events: { kind: string; text: string }[] };
    return events.filter((e) => e.kind === 'user').map((e) => e.text);
  }

  async function conversations(request: APIRequestContext, projectId: number, title: string) {
    const v = (await (await request.get(`/api/projects/${projectId}/manager`, { headers })).json()) as { conversations: { id: number; title: string }[] };
    return v.conversations.filter((c) => c.title === title);
  }

  /** Holds the requests to a URL back until the returned function is called. */
  async function hold(page: Page, url: RegExp) {
    let release = () => {};
    const held = new Promise<void>((r) => (release = r));
    await page.route(url, async (route) => {
      if (route.request().method() === 'POST') await held;
      await route.fallback();
    });
    return release;
  }

  test.beforeEach(async ({ page, request }) => {
    const project = await demo(request);
    await page.goto(`/#/login?token=${token}`);
    await page.goto(`/#/p/${project.id}/manager`);
    await expect(page.getByRole('heading', { name: 'Conversations' })).toBeVisible();
  });

  test('a new conversation opens at once and stays as it is when the server has it', async ({ page, request }) => {
    const project = await demo(request);
    const release = await hold(page, /\/api\/projects\/\d+\/manager$/);
    await page.goto(`/#/p/${project.id}/manager`);
    await page.getByRole('textbox', { name: 'Ask the Manager' }).fill('Opens at once');
    await page.getByRole('button', { name: 'Ask' }).click();
    await expect(bubble(page, 'Opens at once')).toContainText('Sending…');
    await box(page).fill('typed meanwhile');
    await box(page).evaluate((el) => ((el as HTMLElement & { same?: boolean }).same = true));

    release();
    await expect(bubble(page, 'Opens at once')).toContainText(CLOCK);
    await expect(bubble(page, 'Opens at once')).toHaveCount(1);
    await expect(box(page)).toHaveValue('typed meanwhile');
    expect(await box(page).evaluate((el) => (el as HTMLElement & { same?: boolean }).same)).toBe(true); // not remounted
    expect(await conversations(request, project.id, 'Opens at once')).toHaveLength(1);
    await page.getByRole('button', { name: 'Back to conversations' }).click();
    await expect(page.getByRole('textbox', { name: 'Ask the Manager' })).toBeVisible();
  });

  test('follow-ups leave the box at once and arrive in order', async ({ page, request }) => {
    const project = await demo(request);
    const conv = await conversation(request, project.id, 'Order please');
    await page.goto(`/#/p/${project.id}/manager/${conv.id}`);
    await idle(page);
    const release = await hold(page, /\/messages$/);
    for (const text of ['first one', 'second one']) {
      await box(page).fill(text);
      await page.getByRole('button', { name: 'Send' }).click();
      await expect(box(page)).toHaveValue('');
      await expect(bubble(page, text)).toContainText('Sending…');
    }
    release();
    for (const text of ['first one', 'second one']) {
      await expect(bubble(page, text)).toContainText(CLOCK);
      await expect(bubble(page, text)).toHaveCount(1);
    }
    expect(await logged(request, conv.id)).toEqual(['Order please', 'first one', 'second one']);
  });

  test('a failed message says why, survives a reload, and is sent once by Retry', async ({ page, request }) => {
    const project = await demo(request);
    const conv = await conversation(request, project.id, 'Fail please');
    await page.goto(`/#/p/${project.id}/manager/${conv.id}`);
    await idle(page);

    // The server gets the message, but its answer is lost.
    let posts = 0;
    await page.route(/\/api\/events$/, (route) => route.abort()); // no live log either
    await reopen(page);
    await idle(page);
    await page.route(/\/messages$/, async (route) => {
      posts++;
      await route.fetch();
      await route.abort();
    });
    await box(page).fill('answer lost');
    await page.getByRole('button', { name: 'Send' }).click();
    const lost = bubble(page, 'answer lost');
    await expect(lost.getByRole('alert')).toContainText('Could not reach the server');
    await expect(lost.getByRole('button')).toHaveText(['Retry', 'Edit', 'Delete']);
    await page.unroute(/\/messages$/);
    await lost.getByRole('button', { name: 'Retry' }).click();
    await expect(lost).toContainText(CLOCK);
    await expect(lost).toHaveCount(1);
    expect(await logged(request, conv.id)).toEqual(['Fail please', 'answer lost']);
    expect(posts).toBe(1);
    await page.unroute(/\/api\/events$/);

    // The server refuses the next one; the one after it is still sent.
    await reopen(page);
    await idle(page);
    await page.route(/\/messages$/, async (route) => {
      if (route.request().postDataJSON().text !== 'refused') return route.fallback();
      await route.fulfill({ status: 503, json: { error: 'the app is about to restart' } });
    });
    for (const text of ['refused', 'goes through']) {
      await box(page).fill(text);
      await page.getByRole('button', { name: 'Send' }).click();
    }
    const refused = bubble(page, 'refused');
    await expect(refused.getByRole('alert')).toHaveText('Not sent: the app is about to restart');
    await expect(bubble(page, 'goes through')).toContainText(CLOCK);
    posts = 0;
    page.on('request', (r) => {
      if (r.url().endsWith('/messages')) posts++;
    });
    await reopen(page);
    await expect(refused.getByRole('alert')).toHaveText('Not sent: the app is about to restart');
    await idle(page);
    expect(posts).toBe(0); // never on its own

    // The list marks the conversation; Edit and Delete take the bubble away.
    await page.goto(`/#/p/${project.id}/manager`);
    const row = page.locator('.conv').filter({ hasText: 'Fail please' });
    await expect(row).toContainText('Message not sent');
    await row.getByRole('button', { name: /^Fail please/ }).click();
    await box(page).fill('already typed');
    await refused.getByRole('button', { name: 'Edit' }).click();
    await expect(refused).toHaveCount(0);
    await expect(box(page)).toHaveValue('refused\n\nalready typed');
    await page.getByRole('button', { name: 'Send' }).click();
    await expect(bubble(page, 'already typed')).toContainText(CLOCK);
    await box(page).fill('refused');
    await page.getByRole('button', { name: 'Send' }).click();
    const again = page.locator('.unsent.failed');
    await again.getByRole('button', { name: 'Delete' }).click();
    await expect(again).toHaveCount(0);
  });

  test('a message that fails while another screen is open gives a notice that opens it', async ({ page, request }) => {
    const project = await demo(request);
    let fail = () => {};
    const held = new Promise<void>((r) => (fail = r));
    await page.route(/\/api\/projects\/\d+\/manager$/, async (route) => {
      if (route.request().method() !== 'POST') return route.fallback();
      await held;
      await route.fulfill({ status: 500, json: { error: 'start fake: no such program' } });
    });
    await page.goto(`/#/p/${project.id}/manager`);
    await page.getByRole('textbox', { name: 'Ask the Manager' }).fill('Fails elsewhere');
    await page.getByRole('button', { name: 'Ask' }).click();
    await expect(bubble(page, 'Fails elsewhere')).toContainText('Sending…');
    await page.goto(`/#/p/${project.id}/board`);
    await expect(page).toHaveURL(/\/board$/);
    fail();
    await expect(page.locator('.toast')).toContainText('Message not sent: start fake: no such program');
    await page.locator('.toast').getByRole('button', { name: 'Open' }).click();
    const failed = bubble(page, 'Fails elsewhere');
    await expect(failed.getByRole('alert')).toBeVisible();
    await page.goto(`/#/p/${project.id}/manager`);
    await expect(page.locator('.conv').filter({ hasText: 'Fails elsewhere' })).toContainText('Message not sent');

    // Retry, also after a reload, opens the conversation.
    await page.unroute(/\/api\/projects\/\d+\/manager$/);
    await page.locator('.conv').filter({ hasText: 'Fails elsewhere' }).getByRole('button', { name: /^Fails elsewhere/ }).click();
    await reopen(page);
    await failed.getByRole('button', { name: 'Retry' }).click();
    await expect(failed).toContainText(CLOCK);
    await expect(failed).toHaveCount(1);
  });

  test('in the Log tab a message shows at once, and one to an ended run cannot be retried', async ({ page, request }) => {
    const project = await demo(request);
    const made = (await (await request.post(`/api/projects/${project.id}/tickets`, { headers, data: { idea: 'Talk to the agent', start: true } })).json()) as { id: number };
    const detail = async () => (await (await request.get(`/api/tickets/${made.id}`, { headers })).json()) as { runs: { id: number; status: string }[] | null };
    await expect.poll(async () => (await detail()).runs?.[0]?.status, { timeout: 30_000 }).toBe('succeeded');
    // The page still believes the run is going, as in the moment before it hears.
    await page.route(new RegExp(`/api/tickets/${made.id}$`), async (route) => {
      const res = await route.fetch();
      const json = await res.json();
      json.runs[0].status = 'running';
      await route.fulfill({ response: res, json });
    });
    const release = await hold(page, /\/message$/);
    await page.goto(`/#/p/${project.id}/t/${made.id}/log`);
    const field = page.getByRole('textbox', { name: 'Message the agent' });
    await field.fill('too late');
    await page.getByRole('button', { name: 'Send' }).click();
    await expect(field).toHaveValue('');
    const late = bubble(page, 'too late');
    await expect(late).toContainText('Sending…');
    release();
    await expect(late.getByRole('alert')).toContainText('this run has ended');
    await expect(late.getByRole('button')).toHaveText(['Copy', 'Delete']);
    await late.getByRole('button', { name: 'Delete' }).click();
    await expect(late).toHaveCount(0);
  });
});

test('selected text is read aloud with Alt+O or the tap control', async ({ page, request }) => {
  // The browser's speech is faked: it records what is spoken and finishes on demand.
  await page.addInitScript(() => {
    const queue: SpeechSynthesisUtterance[] = [];
    const fake = {
      spoken: [] as string[],
      cancels: 0,
      speak(u: SpeechSynthesisUtterance) {
        fake.spoken.push(u.text);
        queue.push(u);
      },
      cancel() {
        fake.cancels++;
        queue.splice(0).forEach((u) => u.onerror?.(new Event('error') as SpeechSynthesisErrorEvent));
      },
    };
    Object.defineProperty(window, 'speechSynthesis', { value: fake, configurable: true });
    (window as unknown as { fakeSpeech: typeof fake }).fakeSpeech = fake;
  });
  const speech = () => page.evaluate(() => (window as unknown as { fakeSpeech: { spoken: string[]; cancels: number } }).fakeSpeech);
  const select = (el: import('@playwright/test').Locator) =>
    el.evaluate((node) => {
      const r = document.createRange();
      r.selectNodeContents(node);
      getSelection()!.removeAllRanges();
      getSelection()!.addRange(r);
    });
  const readBtn = page.getByRole('button', { name: /^Read aloud/ });
  const stopBtn = page.getByRole('button', { name: 'Stop' });

  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo')!;
  const columns = (await (await request.get(`/api/projects/${project.id}/board`, { headers })).json()).columns as Record<string, { id: number; title: string }[]>;
  const id = Object.values(columns).flat().find((t) => t.title === 'Add a greeting')!.id;

  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/t/${id}/requirement`);
  const heading = page.locator('.md h1', { hasText: 'Add a greeting' });
  const item = page.locator('.md li', { hasText: 'Add a greeting.' });
  await expect(heading).toBeVisible();

  // Nothing selected, nothing reading: Alt+O does nothing and no control shows.
  await page.keyboard.press('Alt+KeyO');
  expect((await speech()).spoken).toEqual([]);
  await expect(readBtn).toHaveCount(0);

  // A rendered heading is read as its words, without the markdown "#".
  await select(heading);
  await expect(readBtn).toBeVisible();
  // On a phone it stays at the bottom centre, above the navigation pill.
  const place = await readBtn.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return { middle: r.left + r.width / 2 - innerWidth / 2, below: innerHeight - r.bottom };
  });
  expect(Math.abs(place.middle)).toBeLessThan(1);
  expect(place.below).toBeCloseTo(152, 0);
  await page.keyboard.press('Alt+KeyO');
  expect((await speech()).spoken).toEqual(['Add a greeting']);
  await expect(stopBtn).toBeVisible();
  // Alt+O again with the same selection stops it.
  await page.keyboard.press('Alt+KeyO');
  await expect(readBtn).toBeVisible();

  // The tap control reads, then turns into Stop, which stops it.
  await readBtn.tap();
  expect((await speech()).spoken).toEqual(['Add a greeting', 'Add a greeting']);
  await stopBtn.tap();
  await expect(stopBtn).toHaveCount(0);

  // Esc stops it.
  await select(heading);
  await page.keyboard.press('Alt+KeyO');
  await expect(stopBtn).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(stopBtn).toHaveCount(0);

  // A different selection replaces the current text; switching tabs and screens keeps reading.
  await select(heading);
  await page.keyboard.press('Alt+KeyO');
  await select(item);
  await page.keyboard.press('Alt+KeyO');
  expect((await speech()).spoken.at(-1)).toBe('Add a greeting.');
  await expect(stopBtn).toBeVisible();
  const cancels = (await speech()).cancels;
  await page.getByRole('navigation', { name: 'Ticket sections' }).getByRole('link', { name: /Log/ }).click();
  await page.getByRole('navigation', { name: 'Main' }).last().getByRole('button', { name: 'More' }).click();
  await page.getByRole('dialog', { name: 'More' }).getByRole('link', { name: 'Settings' }).click();
  await expect(page).toHaveURL(/#\/settings/);
  await expect(stopBtn).toBeVisible();
  expect((await speech()).cancels).toBe(cancels);
  // With nothing selected while reading, Alt+O stops it.
  await page.evaluate(() => getSelection()!.removeAllRanges());
  await page.keyboard.press('Alt+KeyO');
  await expect(stopBtn).toHaveCount(0);

  // Text selected in a field is read, and the key types nothing into it.
  await page.goto(`/#/p/${project.id}/board`);
  await page.getByRole('button', { name: 'New ticket' }).click();
  const field = page.getByRole('dialog', { name: 'New ticket' }).getByRole('textbox', { name: 'Rough idea' });
  await field.fill('Read this field');
  await page.keyboard.press('ControlOrMeta+KeyA');
  await page.keyboard.press('Alt+KeyO');
  expect((await speech()).spoken.at(-1)).toBe('Read this field');
  await expect(field).toHaveText('Read this field');
  // Esc stops the reading and still closes the sheet.
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog', { name: 'New ticket' })).toBeHidden();
  await expect(stopBtn).toHaveCount(0);
});

test('a browser without speech says it cannot read aloud', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, 'speechSynthesis', { value: undefined, configurable: true });
    Object.defineProperty(window, 'SpeechSynthesisUtterance', { value: undefined, configurable: true });
  });
  await page.goto(`/#/login?token=${token}`);
  await page.goto('/#/skills');
  const title = page.getByRole('heading', { name: 'Skills', exact: true });
  await title.evaluate((node) => getSelection()!.selectAllChildren(node));
  await page.keyboard.press('Alt+KeyO');
  await expect(page.getByRole('alert').filter({ hasText: "This browser can't read aloud" })).toBeVisible();
  await page.getByRole('button', { name: /^Read aloud/ }).tap();
  await expect(page.getByRole('alert').filter({ hasText: "This browser can't read aloud" })).toBeVisible();
});

// The app runs on its built-in mock data here (?mock): only the browser matters.
test.describe('on a computer, Read aloud shows next to the selected text', () => {
  const { defaultBrowserType: _, ...chrome } = devices['Desktop Chrome'];
  test.use({ ...chrome, viewport: { width: 1280, height: 800 } });

  type Rect = { left: number; top: number; right: number; bottom: number };
  const read = (page: Page) => page.getByRole('button', { name: /^Read aloud/ });
  const stop = (page: Page) => page.getByRole('button', { name: 'Stop', exact: true });
  const box = async (l: Locator): Promise<Rect> => {
    const b = (await l.boundingBox())!;
    return { left: b.x, top: b.y, right: b.x + b.width, bottom: b.y + b.height };
  };
  /** The box around the selected text itself. */
  const selectionBox = (page: Page) =>
    page.evaluate(() => {
      const r = [...getSelection()!.getRangeAt(0).getClientRects()].filter((c) => c.width > 0);
      return { left: Math.min(...r.map((c) => c.left)), top: Math.min(...r.map((c) => c.top)), right: Math.max(...r.map((c) => c.right)), bottom: Math.max(...r.map((c) => c.bottom)) };
    });
  /** Where a phrase is on the screen. */
  const phrase = (l: Locator, words: string) =>
    l.evaluate((el, w) => {
      const node = el.firstChild as Text;
      const at = node.data.indexOf(w);
      const r = document.createRange();
      r.setStart(node, at);
      r.setEnd(node, at + w.length);
      const { left, top, right, bottom } = r.getBoundingClientRect();
      return { left, top, right, bottom };
    }, words);
  const middle = (r: Rect) => (r.top + r.bottom) / 2;
  const distance = (r: Rect, x: number, y: number) => Math.hypot(Math.max(r.left - x, 0, x - r.right), Math.max(r.top - y, 0, y - r.bottom));
  const spoken = (page: Page) => page.evaluate(() => (window as unknown as { spoken: string[] }).spoken);
  /** Lets the app handle the last input, and draws it. */
  const settle = (page: Page) => page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(done)))));

  async function drag(page: Page, from: [number, number], to: [number, number]) {
    await page.mouse.move(...from);
    await page.mouse.down();
    await page.mouse.move((from[0] + to[0]) / 2, (from[1] + to[1]) / 2);
    await page.mouse.move(...to);
    await settle(page);
    await expect(read(page)).toBeHidden(); // it does not chase the cursor
    await page.mouse.up();
  }

  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      const w = window as unknown as { spoken: string[] };
      w.spoken = [];
      Object.defineProperty(window, 'speechSynthesis', { value: { speak: (u: SpeechSynthesisUtterance) => w.spoken.push(u.text), cancel() {} }, configurable: true });
    });
    await page.goto('/?mock#/p/1/t/101/requirement');
    // Known text: one sentence, a paragraph of many lines, and enough after it to scroll.
    await page.locator('.md').first().evaluate((el) => {
      const long = 'These words fill a paragraph of several lines on every screen. '.repeat(12);
      el.innerHTML = `<p>Before it all.</p><p>One short sentence to select.</p><p>${long}</p>` + '<p>Some more text after that.</p>'.repeat(60);
    });
  });

  test('after dragging, double-clicking and triple-clicking', async ({ page }) => {
    const short = page.locator('.md p').nth(1);
    const long = page.locator('.md p').nth(2);

    // Downwards: below the text, close to the cursor.
    let from = await phrase(short, 'short');
    let to = await phrase(long, 'fill');
    await drag(page, [from.left, middle(from)], [to.right, middle(to)]);
    await expect(read(page)).toBeVisible();
    let button = await box(read(page));
    expect(button.top).toBeGreaterThanOrEqual((await selectionBox(page)).bottom);
    expect(distance(button, to.right, middle(to))).toBeLessThan(60);

    // Upwards: above it.
    from = await phrase(long, 'fill');
    to = await phrase(short, 'short');
    await page.mouse.click(5, 790);
    await expect(read(page)).toHaveCount(0); // cleared with the selection
    await drag(page, [from.right, middle(from)], [to.left, middle(to)]);
    await expect(read(page)).toBeVisible();
    button = await box(read(page));
    expect(button.bottom).toBeLessThanOrEqual((await selectionBox(page)).top);
    expect(distance(button, to.left, middle(to))).toBeLessThan(60);

    // A double-click selects a word.
    await page.mouse.click(5, 790);
    await page.mouse.dblclick((to.left + to.right) / 2, middle(to));
    await expect(read(page)).toBeVisible();
    expect((await page.evaluate(() => getSelection()!.toString())).trim()).toBe('short');
    button = await box(read(page));
    expect(button.top).toBeGreaterThanOrEqual(to.bottom);
    expect(distance(button, to.right, middle(to))).toBeLessThan(60);

    // A triple-click selects the whole paragraph: here one sentence.
    await page.mouse.click(5, 790);
    await page.mouse.click((to.left + to.right) / 2, middle(to), { clickCount: 3 });
    await expect(read(page)).toBeVisible();
    await settle(page);
    button = await box(read(page));
    const sentence = await box(short);
    expect(button.top).toBeGreaterThanOrEqual(sentence.bottom);
    expect(button.top - sentence.bottom).toBeLessThan(20);
    expect(distance(button, to.right, middle(to))).toBeLessThan(60);
    await read(page).click();
    expect(await spoken(page)).toEqual(['One short sentence to select.']);
    await stop(page).click();

    // With several lines, the button goes below the last of them, not over them.
    const line = await phrase(long, 'fill');
    await page.mouse.click(5, 790);
    await page.mouse.click(line.left + 5, middle(line), { clickCount: 3 });
    await expect(read(page)).toBeVisible();
    await settle(page);
    button = await box(read(page));
    const paragraph = await box(long);
    expect(paragraph.bottom - paragraph.top).toBeGreaterThan(60);
    expect(button.top).toBeGreaterThanOrEqual(paragraph.bottom);
    expect(button.top - paragraph.bottom).toBeLessThan(20);

    // Alt+O on other text while reading moves Stop next to that text.
    await read(page).click();
    const other = await phrase(long, 'several');
    const x = other.left + 5;
    await page.mouse.dblclick(x, middle(other));
    await settle(page);
    expect((await box(stop(page))).top).toBeCloseTo(button.top, 0);
    await page.keyboard.press('Alt+KeyO');
    await settle(page);
    const moved = await box(stop(page));
    expect(moved.top).toBeGreaterThanOrEqual(other.bottom);
    expect(distance(moved, x, middle(other))).toBeLessThan(60);
    expect((moved.left + moved.right) / 2).toBeCloseTo(x, 0);
  });

  test('a click that clears the selection never leaves the button in the way', async ({ page }) => {
    const at = await phrase(page.locator('.md p').nth(1), 'short');
    await page.mouse.dblclick(at.left + 5, middle(at));
    await expect(read(page)).toBeVisible();
    await settle(page);
    const old = await box(read(page));
    // The browser may tell the app about the cleared selection only after the next click,
    // which must reach the page: look at what is there as soon as the mouse is released.
    await page.evaluate(([x, y]) => {
      window.addEventListener('selectionchange', (e) => e.stopImmediatePropagation(), true);
      window.addEventListener('mouseup', () => (document.title = document.elementFromPoint(x, y)!.closest('button') ? 'button' : 'page'), true);
    }, [(old.left + old.right) / 2, middle(old)] as const);
    await page.mouse.click(5, 790);
    await expect(page).toHaveTitle('page');
    await settle(page);
    await expect(read(page)).toBeHidden();
  });

  test('follows the text as it scrolls, while Stop stays put', async ({ page }) => {
    const word = page.locator('.md p').nth(20);
    await word.evaluate((el) => el.scrollIntoView({ block: 'center' }));
    const at = await phrase(word, 'more');
    await page.mouse.dblclick(at.left + 5, middle(at));
    await expect(read(page)).toBeVisible();
    await settle(page);
    const before = await box(read(page));
    await page.evaluate(() => scrollBy(0, 100));
    await settle(page);
    expect((await box(read(page))).top).toBeCloseTo(before.top - 100, 0);
    await page.evaluate(() => scrollBy(0, 600));
    await expect(read(page)).toBeHidden();
    await page.evaluate(() => scrollBy(0, -700));
    await expect(read(page)).toBeVisible();
    await settle(page);
    expect((await box(read(page))).top).toBeCloseTo(before.top, 0);

    // Stop takes the exact place of Read aloud, through scrolling, clearing and another screen,
    // also when the text has moved without a scroll, as in a sheet that is still sliding open.
    await word.evaluate((el) => Object.assign(el.style, { position: 'relative', top: '10px' }));
    await page.mouse.move(before.right - 6, middle(before));
    await page.mouse.down();
    await page.mouse.up();
    await expect(stop(page)).toBeVisible();
    const same = async () => {
      await settle(page);
      const now = await box(stop(page));
      for (const side of ['left', 'top', 'right', 'bottom'] as const) expect(now[side]).toBeCloseTo(before[side], 0);
    };
    await same();
    await page.evaluate(() => scrollBy(0, 300));
    await same();
    await page.evaluate(() => getSelection()!.removeAllRanges());
    await same();
    await page.evaluate(() => (location.hash = '#/settings/skills'));
    await expect(page.getByRole('heading', { name: 'Skills', exact: true })).toBeVisible();
    await same();
    // The cursor has not moved: one more click stops it.
    await page.mouse.down();
    await page.mouse.up();
    await expect(stop(page)).toHaveCount(0);
  });

  test('is hidden while the text is behind a bar that stays on top of the page', async ({ page }) => {
    const word = page.locator('.md p').nth(20);
    await word.evaluate((el) => el.scrollIntoView({ block: 'center' }));
    const at = await phrase(word, 'more');
    await page.mouse.dblclick(at.left + 5, middle(at));
    await expect(read(page)).toBeVisible();
    // The ticket's tabs are pinned just below the app's bar.
    const tabs = await box(page.getByRole('navigation', { name: 'Ticket sections' }));
    expect(tabs.top).toBeGreaterThan(0);
    await page.evaluate((by) => scrollBy(0, by), middle(at) - middle(tabs));
    await expect(read(page)).toBeHidden();
    await page.evaluate((by) => scrollBy(0, -by), tabs.bottom - tabs.top);
    await expect(read(page)).toBeVisible();
  });

  test('stays inside the window at every edge', async ({ page }) => {
    await page.evaluate(() => {
      document.querySelector('.md')!.innerHTML = [
        'left:0;top:56px', 'right:0;top:56px', 'left:0;bottom:0', 'right:0;bottom:0',
      ].map((at) => `<p style="position:fixed;margin:0;z-index:5;${at}">corner</p>`).join('');
    });
    for (const corner of await page.locator('.md').first().locator('p').all()) {
      const at = await box(corner);
      await page.mouse.dblclick((at.left + at.right) / 2, middle(at));
      await expect(read(page)).toBeVisible();
      await settle(page);
      const button = await box(read(page));
      expect(button.left).toBeGreaterThanOrEqual(0);
      expect(button.top).toBeGreaterThanOrEqual(0);
      expect(button.right).toBeLessThanOrEqual(1280);
      expect(button.bottom).toBeLessThanOrEqual(800);
      expect(button.top >= at.bottom || button.bottom <= at.top).toBe(true);
    }
  });

  test('after selecting with the keyboard, on the page and in a text box', async ({ page }) => {
    const short = page.locator('.md p').nth(1);
    await short.evaluate((el) => getSelection()!.setBaseAndExtent(el.firstChild!, 4, el.firstChild!, 5));
    for (let i = 0; i < 4; i++) await page.keyboard.press('Shift+ArrowRight');
    await expect(read(page)).toBeVisible();
    await settle(page);
    const word = await phrase(short, 'short');
    let button = await box(read(page));
    expect(button.top).toBeGreaterThanOrEqual(word.bottom);
    expect(distance(button, word.right, word.bottom)).toBeLessThan(20);

    // A plain text box, scrolled inside: the moving end is the start of the selection.
    await page.goto('/?mock#/p/1/manager');
    const field = page.getByRole('textbox', { name: 'Ask the Manager' });
    await field.fill(`${'a line of the question\n'.repeat(20)}the end`);
    await field.press('ControlOrMeta+End');
    for (let i = 0; i < 3; i++) await page.keyboard.press('Shift+ArrowLeft');
    await expect(read(page)).toBeVisible();
    await settle(page);
    button = await box(read(page));
    const area = await box(field);
    // The last line is at the bottom of the box, one short word from its left edge.
    expect(button.bottom).toBeLessThan(area.bottom - 20);
    expect(button.bottom).toBeGreaterThan(area.bottom - 60);
    expect(button.left).toBeLessThan(area.left + 60);
    await read(page).click();
    expect(await spoken(page)).toEqual(['end']);
    await expect(field).toBeFocused();
  });

  test('inside a sheet, where it can be clicked, and Stop outlives the sheet', async ({ page }) => {
    await page.goto('/?mock#/p/1/board');
    await page.getByRole('button', { name: 'New ticket' }).first().click();
    const sheet = page.getByRole('dialog', { name: 'New ticket' });
    const field = sheet.getByRole('textbox', { name: 'Rough idea' });
    await field.fill('Read this field');
    const line = await box(field.locator('.cm-line').first());
    await page.mouse.dblclick(line.left + 60, middle(line));
    await expect(read(page)).toBeVisible();
    await settle(page);
    const before = await box(read(page));
    expect(distance(before, line.left + 60, middle(line))).toBeLessThan(60);
    await read(page).click(); // fails when the sheet covers it
    expect((await spoken(page)).map((t) => t.trim())).toEqual(['this']);
    await expect(sheet).toBeVisible();
    await sheet.getByRole('button', { name: 'Close' }).click();
    await expect(sheet).toBeHidden();
    await expect(stop(page)).toBeVisible();
    expect((await box(stop(page))).top).toBeCloseTo(before.top, 0);
    // A sheet opened while reading does not block Stop either.
    await page.getByRole('button', { name: 'New ticket' }).first().click();
    await expect(sheet).toBeVisible();
    await stop(page).click();
    await expect(stop(page)).toHaveCount(0);
  });
});

// A stream opened before the pairing link signs in is refused, and its retry
// waits seconds: events in between (a ticket's first round) never arrive.
test('live updates start only once a pairing link has signed in', async ({ page }) => {
  const codes: number[] = [];
  page.on('response', (r) => {
    if (r.url().endsWith('/api/events')) codes.push(r.status());
  });
  await page.goto(`/#/login?token=${token}`);
  await page.goto('/#/skills');
  await expect.poll(() => codes).toEqual([200]);
});

// Runs after the tests above, which add the e2e/demo project and its tickets.
test('on a phone every screen fits the width, and the pill reaches every tab', async ({ page, request }) => {
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo')!;
  const created = await (
    await request.post(`/api/projects/${project.id}/tickets`, {
      headers,
      data: { idea: 'A_very_long_unbreakable_ticket_title_that_would_push_the_page_wider_than_any_phone_screen_ever_is', agent: 'fake' },
    })
  ).json();
  // One more of them stays in the backlog.
  await request.post(`/api/projects/${project.id}/tickets`, {
    headers,
    data: { idea: 'Another_very_long_unbreakable_ticket_title_that_would_push_the_page_wider_than_any_phone_screen', agent: 'fake' },
  });
  // The first test leaves "Add a greeting" in Done; its requirement holds a wide code block and table.
  const columns = (await (await request.get(`/api/projects/${project.id}/board`, { headers })).json()).columns as Record<string, { id: number; title: string }[]>;
  const greeting = Object.values(columns).flat().find((t) => t.title === 'Add a greeting')!.id;
  // Started, the fake agent posts round 1, whose intro, question text and option preview each hold a wide code block.
  await request.post(`/api/tickets/${created.id}/start`, { headers });
  await expect.poll(async () => (await ticket(request, created.id)).status, { timeout: 30_000 }).toBe('needs_input');
  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/t/${created.id}/questions`);
  await expect(page.getByText('Where should the greeting go?')).toBeVisible({ timeout: 30_000 });

  const screens = [
    `/#/p/${project.id}/board`,
    `/#/p/${project.id}/backlog`,
    `/#/p/${project.id}/t/${created.id}/requirement`,
    `/#/p/${project.id}/t/${created.id}/questions`,
    `/#/p/${project.id}/t/${greeting}/requirement`,
    `/#/p/${project.id}/manager`,
    `/#/p/${project.id}/schedules`,
    '/#/settings',
    '/#/settings/skills',
    '/#/settings/skills/todo-comments',
    '/#/settings/runs',
    '/#/settings/notifications',
    '/#/settings/appearance',
  ];
  for (const width of [360, 390]) {
    await page.setViewportSize({ width, height: 800 });
    for (const screen of screens) {
      await page.goto(screen);
      await expect(page.locator('main')).not.toBeEmpty();
      await expect(page.getByText('Loading…')).toHaveCount(0);
      const m = await page.evaluate(() => ({
        scroll: document.documentElement.scrollWidth,
        header: document.querySelector('.topbar')!.getBoundingClientRect().width,
        inner: window.innerWidth,
      }));
      expect(m, `${screen} at ${width}px`).toEqual({ scroll: width, header: width, inner: width });
    }
    // Every item of the pill is fully on the screen, its text whole and inside it.
    const items = await page.locator('.bottomnav > *').evaluateAll((els) =>
      els.map((el) => {
        const r = el.getBoundingClientRect();
        const t = (el.querySelector('span') ?? el).getBoundingClientRect();
        return r.left >= 0 && r.right <= innerWidth && t.left >= r.left && t.right <= r.right && t.top >= r.top && t.bottom <= r.bottom;
      }),
    );
    expect(items, `pill at ${width}px`).toEqual([true, true, true]);
    // Each wide block stays inside its card and scrolls sideways to the end of its line.
    // (The greeting's Idea holds a short code block, which is left out.)
    for (const screen of [`/#/p/${project.id}/t/${created.id}/questions`, `/#/p/${project.id}/t/${greeting}/requirement`]) {
      await page.goto(screen);
      const blocks = page.locator('.md pre, .md table');
      await expect(blocks.first()).toBeVisible();
      const all = await blocks.evaluateAll((els) =>
        els
          .filter((el) => el.closest('section')?.querySelector('h2')?.textContent !== 'Idea')
          .map((el) => {
            el.scrollLeft = el.scrollWidth;
            const r = el.getBoundingClientRect();
            const card = el.closest('fieldset, section')!.getBoundingClientRect();
            return { inCard: r.left >= card.left && r.right <= card.right, wide: el.scrollWidth > el.clientWidth, scrolled: el.scrollLeft > 0 };
          }),
      );
      expect(all.length, screen).toBeGreaterThanOrEqual(screen.endsWith('questions') ? 3 : 2);
      for (const b of all) expect(b, `${screen} at ${width}px`).toEqual({ inCard: true, wide: true, scrolled: true });
    }
    // A preview with markdown and no screenshot spans the option's full width.
    await page.goto(`/#/p/${project.id}/t/${created.id}/questions`);
    const preview = page.locator('.preview').first();
    const [box, side] = await Promise.all([preview.boundingBox(), preview.locator('.pv-side').boundingBox()]);
    expect(side!.x).toBeCloseTo(box!.x, 0);
    expect(side!.width).toBeCloseTo(box!.width, 0);
  }

  // Bigger text, and a pill of two tabs and the dots, with big labels.
  await page.goto(`/#/p/${project.id}/board`);
  const px = (sel: string) => page.locator(sel).first().evaluate((el) => parseFloat(getComputedStyle(el).fontSize));
  expect(await px('body')).toBeGreaterThanOrEqual(16);
  const pill = page.getByRole('navigation', { name: 'Main' }).last();
  await expect(pill.locator(':scope > *')).toHaveText(['Board', 'Manager', '']);
  expect(await px('.bottomnav a')).toBeGreaterThanOrEqual(13);

  // Board and Manager: one tap. The Manager opens over the screen, whose address stays.
  await expect(pill.getByRole('link', { name: 'Board' })).toHaveAttribute('aria-current', 'page');
  await pill.getByRole('button', { name: 'Manager' }).click();
  await expect(page.getByRole('complementary', { name: 'Manager' })).toBeVisible();
  await expect(page).toHaveURL(/\/board$/);
  await page.getByRole('button', { name: 'Close the Manager' }).click();
  await expect(page.getByRole('complementary', { name: 'Manager' })).toHaveCount(0);

  // The other tabs: two taps, through More, which then shows where you are.
  for (const [label, url] of [
    ['Backlog', /\/backlog$/],
    ['Jobs', /\/schedules/],
    ['Settings', /#\/settings/],
  ] as const) {
    await pill.getByRole('button', { name: /^More/ }).click();
    await expect(page.getByRole('dialog', { name: 'More' }).getByRole('listitem')).toHaveText(['Backlog', 'Jobs', 'Settings']);
    await page.getByRole('dialog', { name: 'More' }).getByRole('link', { name: label }).click();
    await expect(page).toHaveURL(url);
    await expect(page.getByRole('dialog', { name: 'More' })).toBeHidden();
    await expect(pill.getByRole('button', { name: `More (${label})` })).toBeVisible();
  }

  // Desktop: tabs in the top bar, no bottom bar, 15px text.
  await page.setViewportSize({ width: 1200, height: 800 });
  await expect(page.locator('nav.bottomnav')).toBeHidden();
  await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link')).toHaveText(['Board', 'Backlog', 'Jobs', 'Settings']);
  expect(await px('body')).toBe(15);
});

test('a ticket stays on screen while its tabs change', async ({ page }) => {
  await page.goto('/?mock#/p/1/t/102/log');
  const heading = page.getByRole('heading', { level: 1 });
  await heading.evaluate((el) => ((el as HTMLElement & { same?: boolean }).same = true));
  const tabs = page.getByRole('navigation', { name: 'Ticket sections' });
  for (const [label, url] of [['Requirement', /\/requirement$/], ['Log', /\/log$/]] as const) {
    await tabs.getByRole('link', { name: label }).click();
    await expect(page).toHaveURL(url);
    await expect(tabs.getByRole('link', { name: label })).toHaveAttribute('aria-current', 'page');
    expect(await heading.evaluate((el) => (el as HTMLElement & { same?: boolean }).same)).toBe(true);
  }
});

// The Manager panel over the mock's data: a sidebar on a computer, a sheet on a phone.
test.describe('the Manager panel', () => {
  const panel = (page: Page) => page.getByRole('complementary', { name: 'Manager' });
  const toggle = (page: Page) => page.getByRole('button', { name: 'Manager', exact: true });
  const ask = (page: Page) => panel(page).getByRole('textbox', { name: 'Ask the Manager' });
  const follow = (page: Page) => panel(page).getByRole('textbox', { name: 'Message the Manager' });
  const columns = (page: Page) => page.locator('.columns');
  const at = (page: Page) =>
    columns(page).evaluate((el) => ({ x: Math.round(el.scrollLeft), y: Math.round(el.querySelector('[data-status="in_review"] .list')!.scrollTop) }));
  const go = (page: Page, hash: string) => page.evaluate((h) => (location.hash = h), hash);

  /** Scrolls the board to In review and down in it, and returns where that is. */
  async function scrollBoard(page: Page) {
    await expect(page.locator('[data-status="in_review"] [data-ticket]').first()).toBeAttached();
    // Short columns, so there is something to scroll down.
    await page.addStyleTag({ content: '.list { max-height: 60px }' });
    await columns(page).evaluate((el) => {
      const col = el.querySelector<HTMLElement>('[data-status="in_review"]')!;
      el.scrollTo({ left: col.offsetLeft - el.offsetLeft - 16, behavior: 'instant' });
      col.querySelector('.list')!.scrollTo(0, 10);
    });
    const here = await at(page);
    expect(here.x).toBeGreaterThan(200);
    expect(here.y).toBe(10);
    // The board notes its place on the scroll event, a frame later.
    await expect.poll(() => page.evaluate(() => JSON.parse(sessionStorage.getItem('ra-board/1') ?? '{"y":{}}').y.in_review)).toBe(10);
    return here;
  }

  test.describe('on a computer', () => {
    test.beforeEach(async ({ page }) => {
      await page.setViewportSize({ width: 1280, height: 800 });
      await page.goto('/?mock#/p/1/board');
      await expect(toggle(page)).toBeVisible();
    });

    test('opens beside every screen, which stays usable, and is still open after a reload', async ({ page }) => {
      for (const hash of ['#/p/1/board', '#/p/1/t/101/log', '#/p/1/backlog', '#/p/1/schedules', '#/settings/runs']) {
        await go(page, hash);
        await toggle(page).click();
        await expect(ask(page)).toBeVisible();
        expect(new URL(page.url()).hash).toBe(hash);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(1280);
        await toggle(page).click();
        await expect(panel(page)).toHaveCount(0);
      }
      await page.reload();
      await expect(toggle(page)).toBeVisible();
      await expect(panel(page)).toHaveCount(0);

      await go(page, '#/p/1/board');
      const here = await scrollBoard(page);
      await toggle(page).click();
      await ask(page).fill('What is on the board?');
      await ask(page).press('Control+Enter');
      await expect(panel(page).getByText('are on PATH')).toBeVisible();
      expect(await at(page)).toEqual(here);
      const side = (await panel(page).boundingBox())!;
      const button = (await page.getByRole('button', { name: 'New ticket' }).boundingBox())!;
      expect(button.x + button.width).toBeLessThanOrEqual(side.x);
      expect(await columns(page).evaluate((el) => el.getBoundingClientRect().right)).toBeLessThanOrEqual(side.x);
      await page.locator('[data-status="in_review"] [data-ticket]').first().click();
      await expect(page).toHaveURL(/\/t\/\d+/);
      await expect(panel(page).getByText('are on PATH')).toBeVisible();

      await page.reload();
      await expect(panel(page)).toBeVisible();
    });

    test('keeps the conversation and the half-typed message, for each project', async ({ page }) => {
      await toggle(page).click();
      await panel(page).locator('.conv .open').first().click();
      await expect(panel(page).getByRole('heading', { level: 3 }).first()).not.toHaveText('Conversation'); // loaded
      const title = await panel(page).getByRole('heading', { level: 3 }).first().textContent();
      await follow(page).fill('half a mess');
      await toggle(page).click();
      await go(page, '#/p/1/backlog');
      await toggle(page).click();
      await expect(panel(page).getByRole('heading', { level: 3 }).first()).toHaveText(title!);
      await expect(follow(page)).toHaveValue('half a mess');
      // Another project has its own.
      await go(page, '#/p/2/board');
      await expect(ask(page)).toHaveValue('');
      await go(page, '#/p/1/board');
      await expect(follow(page)).toHaveValue('half a mess');
    });

    test('changes the model and the board checks, creates a draft, and deletes one or all conversations', async ({ page }) => {
      await toggle(page).click();
      const rows = panel(page).locator('.conv');
      await expect(rows.first()).toBeVisible();
      const before = await rows.count();
      const checks = panel(page).getByRole('checkbox', { name: /Check the board on its own/ });
      const on = await checks.isChecked();
      await checks.click();
      await expect(page.locator('.toast')).toHaveText('Saved');
      expect(await checks.isChecked()).toBe(!on);

      await rows.filter({ hasText: 'flaky e2e test' }).locator('.open').click();
      await panel(page).locator('.pickers summary').click();
      await panel(page).locator('.pickers').getByText('Sonnet').first().click();
      await expect(panel(page).locator('.pickers summary')).toContainText('Sonnet');
      const draft = panel(page).getByRole('article', { name: 'Ticket draft' }).filter({ has: page.locator('button.primary:enabled') }).first();
      await draft.getByRole('button', { name: 'Create', exact: true }).click();
      await expect(panel(page).getByText(/^Created #\d+/).first()).toBeVisible();

      const confirm = page.getByRole('dialog');
      await panel(page).getByRole('button', { name: 'Delete conversation' }).click();
      await confirm.getByRole('button', { name: 'Delete', exact: true }).click();
      await expect(rows).toHaveCount(before - 1); // back on the list
      await panel(page).getByRole('button', { name: 'Delete all' }).click();
      await confirm.getByRole('button', { name: 'Delete', exact: true }).click();
      await expect(panel(page).getByText('No conversations yet.')).toBeVisible();
    });

    test('names the open ticket and sends it along', async ({ page }) => {
      await toggle(page).click();
      await expect(ask(page)).toBeVisible();
      await expect(panel(page).getByText(/Looking at/)).toHaveCount(0);
      const card = page.locator('[data-ticket="101"]');
      await card.click();
      await expect(panel(page).getByText(/Looking at #101 \S/)).toBeVisible();
      await ask(page).fill('what is the state of this ticket?');
      await ask(page).press('Control+Enter');
      await expect(panel(page).getByText(/You have #101 open/)).toBeVisible();
      await go(page, '#/p/1/board');
      await expect(panel(page).getByText(/Looking at/)).toHaveCount(0);
      await follow(page).fill('and now?');
      await follow(page).press('Control+Enter');
      await expect(panel(page).getByText('are on PATH')).toBeVisible();
      // A ticket link in the answer opens the ticket, and the panel stays.
      await panel(page).getByRole('link', { name: '#102' }).click();
      await expect(page).toHaveURL(/\/t\/102/);
      await expect(panel(page)).toBeVisible();
    });
  });

  test.describe('on a phone', () => {
    test.beforeEach(async ({ page }) => {
      await page.goto('/?mock#/p/1/board');
      await expect(toggle(page)).toBeVisible();
    });

    test('is a sheet that leaves the screen as it was, also by the back gesture', async ({ page }) => {
      const here = await scrollBoard(page);
      await toggle(page).click();
      await expect(ask(page)).toBeVisible();
      await expect(page).toHaveURL(/\/board$/);
      const sheet = (await panel(page).boundingBox())!;
      const screen = page.viewportSize()!;
      expect(sheet.width).toBe(screen.width);
      expect(sheet.height).toBeGreaterThan(screen.height * 0.85);
      await page.getByRole('button', { name: 'Close the Manager' }).click();
      await expect(panel(page)).toHaveCount(0);
      expect(await at(page)).toEqual(here);

      await toggle(page).click();
      await expect(ask(page)).toBeVisible();
      await page.goBack();
      await expect(panel(page)).toHaveCount(0);
      await expect(page).toHaveURL(/\/board$/);
      expect(await at(page)).toEqual(here);

      await toggle(page).click();
      await page.reload();
      await expect(toggle(page)).toBeVisible();
      await expect(panel(page)).toHaveCount(0);
    });

    test('closes for a ticket link, and back leads to the screen before it', async ({ page }) => {
      await toggle(page).click();
      await ask(page).fill('which tools?');
      await page.getByRole('button', { name: 'Ask', exact: true }).click();
      await panel(page).getByRole('link', { name: '#102' }).click();
      await expect(page).toHaveURL(/\/t\/102/);
      await expect(panel(page)).toHaveCount(0);
      // The same link again, over the ticket itself.
      await toggle(page).click();
      await panel(page).getByRole('link', { name: '#102' }).click();
      await expect(panel(page)).toHaveCount(0);
      await expect(page).toHaveURL(/\/t\/102/);
      await page.goBack();
      await expect(page).toHaveURL(/\/board$/);
      await expect(panel(page)).toHaveCount(0);
    });

    test('opened while a ticket loads, it still leaves no step behind', async ({ page }) => {
      // The ticket names its tab in the address only once it has loaded, under the open sheet.
      await page.evaluate(() => {
        addEventListener('hashchange', () => [...document.querySelectorAll('button')].find((b) => b.checkVisibility() && b.textContent?.trim() === 'Manager')!.click(), { once: true });
        location.hash = '#/p/1/t/102';
      });
      await expect(panel(page)).toBeVisible();
      await expect(page).toHaveURL(/\/t\/102\/log$/);
      await page.getByRole('button', { name: 'Close the Manager' }).click();
      await expect(panel(page)).toHaveCount(0);
      await expect(page).toHaveURL(/\/t\/102\/log$/);
      await page.goBack();
      await expect(page).toHaveURL(/\/board$/);
    });

    test('keeps the message box above the keyboard', async ({ page }) => {
      await toggle(page).click();
      await panel(page).locator('.conv .open').first().click();
      await expect(follow(page)).toBeVisible();
      // A keyboard shrinks the visual viewport only.
      await page.evaluate(() => {
        Object.defineProperty(visualViewport!, 'height', { value: innerHeight - 300, configurable: true });
        visualViewport!.dispatchEvent(new Event('resize'));
      });
      const visible = page.viewportSize()!.height - 300;
      await expect.poll(async () => { const b = (await follow(page).boundingBox())!; return b.y + b.height; }).toBeLessThanOrEqual(visible);
    });
  });

  test('a Manager link opens its conversation over the screen on show', async ({ page }) => {
    await page.goto('/?mock#/p/1/t/101/log');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await toggle(page).click();
    await panel(page).locator('.conv .open').first().click();
    await expect(panel(page).getByRole('heading', { level: 3 }).first()).not.toHaveText('Conversation'); // loaded
    const title = await panel(page).getByRole('heading', { level: 3 }).first().textContent();
    const id = await page.evaluate(() => JSON.parse(sessionStorage.getItem('ra-manager-shown')!)[1].conversationId as number);
    await page.getByRole('button', { name: 'Back to conversations' }).click();
    await page.getByRole('button', { name: 'Close the Manager' }).click();
    // The screen under it is neither built anew nor scrolled.
    const heading = page.getByRole('heading', { level: 1 });
    await heading.evaluate((el) => ((el as HTMLElement & { same?: boolean }).same = true));
    await page.addStyleTag({ content: 'main { min-height: 3000px }' });
    await page.evaluate(() => scrollTo(0, 150));
    await go(page, `#/p/1/manager/${id}`);
    await expect(panel(page).getByRole('heading', { level: 3 }).first()).toHaveText(title!);
    await expect(page).toHaveURL(/\/t\/101\/log$/);
    expect(await heading.evaluate((el) => (el as HTMLElement & { same?: boolean }).same)).toBe(true);
    expect(await page.evaluate(() => scrollY)).toBe(150);
  });

  test('a Manager link of another project switches to it', async ({ page }) => {
    for (const start of ['#/', '#/p/1/backlog', '#/settings/runs']) {
      await page.goto('/?mock#/p/1/board');
      await expect(toggle(page)).toBeVisible();
      await go(page, start);
      await go(page, '#/p/2/manager');
      await expect(ask(page)).toBeVisible();
      await expect(page.locator('.pname')).not.toHaveText('sprintmind');
      await page.goto('about:blank');
    }
  });

  test('the board comes back to the same place from every screen', async ({ page }) => {
    await page.goto('/?mock#/p/1/board');
    const here = await scrollBoard(page);
    for (const hash of ['#/p/1/t/101/log', '#/p/1/backlog', '#/p/1/schedules', '#/settings/runs']) {
      await go(page, hash);
      await expect(columns(page)).toHaveCount(0);
      await go(page, '#/p/1/board');
      await expect.poll(() => at(page).catch(() => null)).toEqual(here);
    }
  });
});
