import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');

describe('VB-1: plain-language summaries + risk labels', () => {
  it('SummaryCard renders What I did with the three rows', () => {
    const card = source('components/canvas/SummaryCard.tsx');
    expect(card).toContain('data-summary-card');
    expect(card).toContain("'What I did'");
    for (const row of ['What I did', 'Why it matters', 'What to check']) {
      expect(card).toContain(row);
    }
    // Glossary tooltips render inside the card (jargon never unexplained).
    expect(card).toContain('GlossaryTerm');
  });

  it('the glossary carries plain explanations for the core terms', () => {
    const glossary = source('lib/glossary.ts');
    for (const term of ['commit', 'branch', 'dependency', 'port', 'build']) {
      expect(glossary).toContain(`${term}:`);
    }
    expect(glossary).toContain('A saved snapshot of your project at one moment.');
  });

  it('the feed renders data-summary parts as SummaryCards', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain("part.type === 'data-summary'");
    expect(feed).toContain('<SummaryCard');
    expect(feed).toContain("from '@/components/canvas/SummaryCard'");
  });

  it('approval cards show the risk label and the plain sentence', () => {
    const card = source('components/canvas/ApprovalCard.tsx');
    expect(card).toContain('data-risk={approval.risk}');
    expect(card).toContain('Risk: {approval.risk}');
    expect(card).toContain('approval.plain_reason');
    const data = source('lib/approval-cards.ts');
    expect(data).toContain("risk?: 'low' | 'medium' | 'high'");
    expect(data).toContain('plain_reason?: string');
  });

  it('the turn diff hides code behind Show code in vibe mode', () => {
    const card = source('components/canvas/TurnDiffCard.tsx');
    expect(card).toContain('vibeMode = false');
    expect(card).toContain("'Hide code' : 'Show code'");
    expect(card).toContain('{showCode && filesWithHunks.map(');
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('vibeMode={vibeMode}');
  });
});
