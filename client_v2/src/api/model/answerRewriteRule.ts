/**
 * A single answer rewriting rule.
 */
export interface AnswerRewriteRule {
    /** Human-readable rule name. */
    name?: string;
    /**
     * IP networks to match against answer addresses.  Longest-prefix match is used.
     * @minItems 1
     */
    from: string[];
    /**
     * Replacement IP addresses.  The replacement must contain at least one address of each family present in from.
     * @minItems 1
     */
    to: string[];
    /**
     * Optional upper bound for the TTL of rewritten records, in seconds.
     * @minimum 0
     * @maximum 2147483647
     */
    ttl?: number;
}
