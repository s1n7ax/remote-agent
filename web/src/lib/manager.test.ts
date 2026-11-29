import { describe, expect, it } from 'vitest';
import { linkTickets } from './markdown';

describe('linkTickets', () => {
  it('links bare ticket mentions to the ticket in the app', () => {
    expect(linkTickets('#12 failed; see #3.', 1)).toBe('[#12](#/p/1/t/12/questions) failed; see [#3](#/p/1/t/3/questions).');
  });
  it('leaves links, URLs, headings and code alone', () => {
    const md = '[#12](http://x/#/p/1/t/12) http://x/#/p/1 `#7` ```\n#8\n``` ## 9 a#5';
    expect(linkTickets(md, 1)).toBe(md);
  });
});
