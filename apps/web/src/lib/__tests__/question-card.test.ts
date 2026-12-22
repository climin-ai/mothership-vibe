import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { QuestionCard, QuestionSummary } from '@/components/composer/QuestionCard';
import {
  buildDelegatedAnswers,
  formatQuestionSummary,
  readQuestionEvent,
  recommendedOptionLabel,
  type QuestionDto,
  type QuestionEventData,
} from '@/lib/question-cards';
import { isRenderableFeedPart } from '@/lib/feed-parts';

const singleQuestion: QuestionEventData = {
  question_id: 'q_1',
  session_id: 'sess_1',
  run_id: 'run_1',
  questions: [
    {
      id: 'db',
      header: 'Database',
      question: 'Which database should the app use?',
      multi_select: false,
      options: [
        { label: 'SQLite (Recommended)', description: 'Simple, embedded, no setup' },
        { label: 'Postgres', description: 'Better for many concurrent users' },
      ],
    },
  ],
};

describe('VB-11 question-cards helpers', () => {
  it('parses valid data-question parts and rejects malformed ones', () => {
    expect(readQuestionEvent({ type: 'data-question', data: singleQuestion })).toEqual(
      singleQuestion,
    );
    expect(readQuestionEvent({ type: 'data-approval', data: singleQuestion })).toBeNull();
    expect(readQuestionEvent({ type: 'data-question', data: { question_id: 'q_1' } })).toBeNull();
    expect(
      readQuestionEvent({
        type: 'data-question',
        data: { question_id: 'q_1', questions: [{ id: 'a', header: 'H', question: 'Q', options: [] }] },
      }),
    ).toBeNull();
  });

  it('picks the recommended option and builds delegated answers', () => {
    expect(recommendedOptionLabel(singleQuestion.questions[0]!.options)).toBe(
      'SQLite (Recommended)',
    );
    expect(buildDelegatedAnswers(singleQuestion.questions)).toEqual([
      {
        id: 'db',
        selected: ['SQLite (Recommended)'],
        other: null,
        delegated: true,
      },
    ]);
  });

  it('formats answered, skipped, delegated, and expired summaries', () => {
    const base: QuestionDto = {
      id: 'q_1',
      session_id: 'sess_1',
      run_id: 'run_1',
      tool_call_id: 'tc_1',
      questions: singleQuestion.questions,
      status: 'answered',
      answer: {
        answers: [{ id: 'db', selected: ['SQLite (Recommended)'], other: null, delegated: false }],
        skipped: false,
      },
      created_at: '2026-12-22T00:00:00.000Z',
      answered_at: '2026-12-22T00:00:05.000Z',
    };
    expect(formatQuestionSummary(base)).toBe('You chose: Database: SQLite (Recommended)');
    expect(
      formatQuestionSummary({
        ...base,
        answer: {
          answers: [{ id: 'db', selected: ['SQLite (Recommended)'], other: null, delegated: true }],
          skipped: false,
        },
      }),
    ).toContain('(delegated)');
    expect(formatQuestionSummary({ ...base, status: 'skipped' })).toBe('Skipped');
    expect(formatQuestionSummary({ ...base, status: 'expired' })).toBe('Expired (run stopped)');
  });

  it('treats data-question as renderable in the feed', () => {
    expect(
      isRenderableFeedPart({ type: 'data-question', data: singleQuestion } as never),
    ).toBe(true);
  });
});

describe('VB-11 QuestionCard', () => {
  it('renders accessible radiogroup, options, Decide for me, Skip, and Other', () => {
    const html = renderToStaticMarkup(
      createElement(QuestionCard, {
        question: singleQuestion,
        onSubmit: () => undefined,
        onSkip: () => undefined,
      }),
    );
    expect(html).toContain('role="radiogroup"');
    expect(html).toContain('role="radio"');
    expect(html).toContain('Database');
    expect(html).toContain('Which database should the app use?');
    expect(html).toContain('SQLite (Recommended)');
    expect(html).toContain('Postgres');
    expect(html).toContain('Decide for me');
    expect(html).toContain('Skip');
    expect(html).toContain('Other…');
    expect(html).toContain('aria-label="Collapse question"');
  });

  it('renders multi-question stepper controls and QuestionSummary', () => {
    const multi: QuestionEventData = {
      question_id: 'q_2',
      questions: [
        singleQuestion.questions[0]!,
        {
          id: 'auth',
          header: 'Auth',
          question: 'Need authentication?',
          multi_select: true,
          options: [
            { label: 'No auth (Recommended)', description: 'Local single-user app' },
            { label: 'Magic link', description: 'Email sign-in' },
          ],
        },
      ],
    };
    const html = renderToStaticMarkup(
      createElement(QuestionCard, {
        question: multi,
        onSubmit: () => undefined,
        onSkip: () => undefined,
      }),
    );
    expect(html).toContain('1 / 2');
    expect(html).toContain('Next');

    const summaryHtml = renderToStaticMarkup(createElement(QuestionSummary, { question: multi }));
    expect(summaryHtml).toContain('Asked: Database, Auth');
  });
});
