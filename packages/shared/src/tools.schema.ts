import { z } from 'zod';

/**
 * The agent is locked to seven tools plus `ask_user` (vibe.md VB-11; PRD.md §4).
 * Tool argument names are part of the public contract with the model and must
 * never be renamed.
 */
export const TOOL_NAMES = [
  'list_files',
  'read_file',
  'write_file',
  'search_code',
  'run_command',
  'git_diff',
  'web_fetch',
  'ask_user',
] as const;

export const toolNameSchema = z.enum(TOOL_NAMES);
export type ToolName = z.infer<typeof toolNameSchema>;

/**
 * Hard safety caps. Every limit is expressed in bytes with 1 KB = 1024 bytes and
 * stops at the first applicable limit, reporting truncation (PRD.md §4).
 */
export const TOOL_LIMITS = {
  /** read_file: cap the returned slice so one file cannot flood the context window. */
  READ_FILE_MAX_LINES: 500,
  READ_FILE_MAX_BYTES: 50 * 1024,
  /** search_code: ripgrep must finish fast and return few hits. */
  SEARCH_CODE_TIMEOUT_MS: 5_000,
  SEARCH_CODE_MAX_MATCHES: 50,
  /** run_command: default shell timeout; the operator may raise it. */
  RUN_COMMAND_TIMEOUT_MS: 60_000,
  /** The hard ceiling for RUN_COMMAND_TIMEOUT_SECONDS (PRD.md §4). */
  RUN_COMMAND_MAX_TIMEOUT_MS: 600_000,
  RUN_COMMAND_MAX_OUTPUT_BYTES: 20 * 1024,
  /** git_diff: the LLM only ever sees a small diff. */
  GIT_DIFF_MAX_BYTES: 50 * 1024,
  /** list_files: bounded traversal. */
  LIST_FILES_MAX_DEPTH: 10,
  LIST_FILES_MAX_ENTRIES: 2_000,
  /** ask_user: one multiple-choice pause (vibe.md VB-11). */
  ASK_USER_MAX_QUESTIONS: 4,
  ASK_USER_MIN_OPTIONS: 2,
  ASK_USER_MAX_OPTIONS: 4,
  ASK_USER_HEADER_MAX_CHARS: 12,
  ASK_USER_OTHER_MAX_CHARS: 2_000,
  QUESTION_MAX_PER_RUN_DEFAULT: 5,
  QUESTION_MAX_PER_RUN_LIMIT: 20,
  /** web_fetch: SSRF-safe read-only URL fetch limits (PRD.md §4). */
  WEB_FETCH_TIMEOUT_MS: 10_000,
  WEB_FETCH_MAX_RAW_BYTES: 2 * 1024 * 1024,
  WEB_FETCH_MAX_BYTES: 50 * 1024,
  WEB_FETCH_MAX_REDIRECTS: 5,
} as const;

/** Directory entries the traversal tools always skip. */
export const IGNORED_PATH_SEGMENTS = ['.git', 'node_modules'] as const;

/**
 * Paths that can never be written through either file or shell tools, in every
 * permission mode (PRD.md §4, docs/AUTH_SECURITY.md §3).
 */
export const PROTECTED_PATH_SEGMENTS = ['.git', '.env'] as const;

/**
 * B3: templates hold no real credentials, so they stay readable and writable.
 * Without this exemption the `.env.` prefix match made `.env.example`
 * unreadable, unwritable, and invisible to the diff review — which broke the
 * one file a repo is supposed to commit.
 */
export const ENV_TEMPLATE_NAMES = ['.env.example', '.env.sample'] as const;

/**
 * One decision for every caller: is this path segment off limits?
 *
 * `.env` and `.env.local` are protected; `.env.example` and `.env.sample` are not.
 */
export function isProtectedPathSegment(segment: string): boolean {
  if ((ENV_TEMPLATE_NAMES as readonly string[]).includes(segment)) return false;

  return PROTECTED_PATH_SEGMENTS.some(
    (protectedName) => segment === protectedName || segment.startsWith(`${protectedName}.`),
  );
}

export const listFilesArgsSchema = z
  .object({
    path: z.string().optional(),
    maxDepth: z.number().int().min(1).max(TOOL_LIMITS.LIST_FILES_MAX_DEPTH).optional(),
  })
  .strict();

export const readFileArgsSchema = z
  .object({
    path: z.string().min(1),
    startLine: z.number().int().min(1).optional(),
    endLine: z.number().int().min(1).optional(),
  })
  .strict()
  .refine(
    (value) =>
      value.startLine === undefined ||
      value.endLine === undefined ||
      value.endLine >= value.startLine,
    { message: 'endLine must be greater than or equal to startLine', path: ['endLine'] },
  );

export const writeFileArgsSchema = z
  .object({
    path: z.string().min(1),
    content: z.string(),
  })
  .strict();

export const searchCodeArgsSchema = z
  .object({
    query: z.string().min(1),
    path: z.string().optional(),
  })
  .strict();

export const runCommandArgsSchema = z
  .object({
    command: z.string().min(1),
    cwd: z.string().optional(),
  })
  .strict();

export const gitDiffArgsSchema = z
  .object({
    staged: z.boolean().optional(),
  })
  .strict();

export const webFetchArgsSchema = z
  .object({
    url: z.string().trim().min(1).max(2048),
  })
  .strict();

export const askUserOptionSchema = z
  .object({
    label: z.string().trim().min(1).max(120),
    description: z.string().trim().min(1).max(400),
  })
  .strict();

export const askUserQuestionSchema = z
  .object({
    id: z.string().trim().min(1).max(64),
    header: z.string().trim().min(1).max(TOOL_LIMITS.ASK_USER_HEADER_MAX_CHARS),
    question: z.string().trim().min(1).max(1_000),
    options: z
      .array(askUserOptionSchema)
      .min(TOOL_LIMITS.ASK_USER_MIN_OPTIONS)
      .max(TOOL_LIMITS.ASK_USER_MAX_OPTIONS),
    multiSelect: z.boolean(),
  })
  .strict()
  .refine(
    (value) => new Set(value.options.map((option) => option.label)).size === value.options.length,
    { message: 'Option labels must be unique', path: ['options'] },
  );

export const askUserArgsSchema = z
  .object({
    questions: z
      .array(askUserQuestionSchema)
      .min(1)
      .max(TOOL_LIMITS.ASK_USER_MAX_QUESTIONS)
      .refine(
        (questions) => new Set(questions.map((question) => question.id)).size === questions.length,
        { message: 'Question ids must be unique', path: ['questions'] },
      ),
  })
  .strict();

/** Map of tool name → its validated argument schema. */
export const toolArgsSchemas = {
  list_files: listFilesArgsSchema,
  read_file: readFileArgsSchema,
  write_file: writeFileArgsSchema,
  search_code: searchCodeArgsSchema,
  run_command: runCommandArgsSchema,
  git_diff: gitDiffArgsSchema,
  web_fetch: webFetchArgsSchema,
  ask_user: askUserArgsSchema,
} as const satisfies Record<ToolName, z.ZodTypeAny>;

export type ListFilesArgs = z.infer<typeof listFilesArgsSchema>;
export type ReadFileArgs = z.infer<typeof readFileArgsSchema>;
export type WriteFileArgs = z.infer<typeof writeFileArgsSchema>;
export type SearchCodeArgs = z.infer<typeof searchCodeArgsSchema>;
export type RunCommandArgs = z.infer<typeof runCommandArgsSchema>;
export type GitDiffArgs = z.infer<typeof gitDiffArgsSchema>;
export type WebFetchArgs = z.infer<typeof webFetchArgsSchema>;
export type AskUserArgs = z.infer<typeof askUserArgsSchema>;
export type AskUserQuestion = z.infer<typeof askUserQuestionSchema>;
export type AskUserOption = z.infer<typeof askUserOptionSchema>;

/**
 * Structured result returned to the model instead of throwing. A blocked or
 * failing tool never crashes the HTTP stream (ARCHITECTURE.md §4.2).
 */
export interface ToolResult {
  ok: boolean;
  /** Short human/model readable summary. */
  output: string;
  /** Set when output was cut by a cap. */
  truncated?: boolean;
  /** Process exit code, for run_command. */
  exitCode?: number;
  /** Machine-readable refusal reason, for blocked calls. */
  blocked?:
    'sandbox_violation' | 'protected_path' | 'read_only' | 'approval_required' | 'doom_loop';
}
