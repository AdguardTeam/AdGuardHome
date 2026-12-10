import type { FilteringReason } from './filteringReason';

export type QueryLogParams = {
    /**
     * Filter by older than
     */
    older_than?: string;
    /**
     * Specify the ranking number of the first item on the page.  Even though it is possible to use "offset" and "older_than", we recommend choosing one of them and sticking to it.  The sum of offset and limit should not exceed 2147483647.  If the given offset is invalid, the default value will be used instead.
     * @minimum 0
     * @maximum 2147483647
     */
    offset?: number;
    /**
     * Limit the number of records to be returned.  The sum of offset and limit should not exceed 2147483647.  If the given limit is invalid, the default value will be used instead.
     * @minimum 0
     * @maximum 2147483647
     */
    limit?: number;
    /**
     * Filter by domain name or client IP
     */
    search?: string;
    /**
     * Filter by response filtering reason.  Multiple reasons can be provided.
     */
    reason?: FilteringReason[];
};
