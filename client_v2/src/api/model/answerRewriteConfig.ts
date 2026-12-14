import type { AnswerRewriteRule } from './answerRewriteRule';

/**
 * Answer rewriting configuration.
 */
export interface AnswerRewriteConfig {
    /** Whether answer rewriting is enabled. */
    enabled: boolean;
    /** The list of answer rewriting rules. */
    rules: AnswerRewriteRule[];
}
