import { test, expect, type Page } from '@playwright/test';

import { login } from '../helpers/login';

type RewriteEntry = {
    domain: string;
    answer: string;
    enabled?: boolean;
};

const ADD_REWRITE: RewriteEntry = {
    domain: 'e2e-add-example.org',
    answer: '192.168.1.100',
};
const SELF_REWRITE: RewriteEntry = {
    domain: 'e2e-self-rewrite-example.org',
    answer: 'e2e-self-rewrite-example.org',
};
const TOGGLE_REWRITE: RewriteEntry = {
    domain: 'e2e-toggle-example.org',
    answer: '192.168.1.101',
    enabled: true,
};
const SOURCE_REWRITE: RewriteEntry = {
    domain: 'e2e-update-source-example.org',
    answer: '192.168.1.102',
    enabled: true,
};
const UPDATED_REWRITE: RewriteEntry = {
    domain: 'e2e-update-target-example.org',
    answer: '192.168.1.200',
    enabled: true,
};
const DELETE_REWRITE: RewriteEntry = {
    domain: 'e2e-delete-example.org',
    answer: '192.168.1.103',
    enabled: true,
};
const SHARED_DOMAIN_FIRST: RewriteEntry = {
    domain: 'e2e-shared-domain-example.org',
    answer: '192.168.1.104',
    enabled: true,
};
const SHARED_DOMAIN_SECOND: RewriteEntry = {
    domain: 'e2e-shared-domain-example.org',
    answer: '192.168.1.105',
    enabled: true,
};

const openDnsRewritesPage = async (page: Page) => {
    await page.goto('/#dns_rewrites');
    // "DNS rewrites" also labels the sidebar Filters item, which auto-expands on
    // this route, so a bare text assertion is a strict-mode violation.
    await expect(page.getByTestId('add-rewrite')).toBeVisible();
};

const listRewrites = async (page: Page): Promise<RewriteEntry[]> => {
    const response = await page.request.get('/control/rewrite/list');
    expect(response.ok()).toBeTruthy();

    return response.json();
};

const removeRewriteIfPresent = async (page: Page, domain: string) => {
    const rewrites = await listRewrites(page);

    for (const rewrite of rewrites.filter((item) => item.domain === domain)) {
        const response = await page.request.post('/control/rewrite/delete', {
            data: rewrite,
        });

        expect(response.ok()).toBeTruthy();
    }
};

const addRewriteViaApi = async (page: Page, rewrite: RewriteEntry) => {
    await removeRewriteIfPresent(page, rewrite.domain);

    const response = await page.request.post('/control/rewrite/add', {
        data: rewrite,
    });

    expect(response.ok()).toBeTruthy();
};

const expectRewriteVisible = async (page: Page, rewrite: RewriteEntry) => {
    await expect(page.getByText(rewrite.domain, { exact: true }).first()).toBeVisible({
        timeout: 15_000,
    });
    await expect(page.getByText(rewrite.answer, { exact: true }).first()).toBeVisible({
        timeout: 15_000,
    });
};

const toggleGlobalRewrite = async (page: Page, targetEnabled: boolean) => {
    const globalToggleInput = page.locator('input#rewrite_global_enabled');
    const globalToggleLabel = page.locator('label[for="rewrite_global_enabled"]');

    await expect(globalToggleInput).toBeAttached();
    await expect(globalToggleLabel).toBeVisible();

    if ((await globalToggleInput.isChecked()) === targetEnabled) {
        return;
    }

    await globalToggleLabel.click();

    const confirmButton = page.getByTestId(
        targetEnabled ? 'confirm-enable-rewrites' : 'confirm-disable-rewrites',
    );
    await expect(confirmButton).toBeVisible({ timeout: 10_000 });
    await confirmButton.click();

    if (targetEnabled) {
        await expect(globalToggleInput).toBeChecked();
    } else {
        await expect(globalToggleInput).not.toBeChecked();
    }
};

test.describe('DNS Rewrites', () => {
    // TODO(ik): fragile tests, need to rewrite later
    test.skip(() => !!process.env.CI, 'Skipped on CI: fragile tests');

    test.beforeEach(async ({ page }) => {
        await login(page);
    });

    test('should add a new DNS rewrite', async ({ page }) => {
        await removeRewriteIfPresent(page, ADD_REWRITE.domain);
        await openDnsRewritesPage(page);

        const addButton = page.getByTestId('add-rewrite');
        await expect(addButton).toBeVisible();
        await addButton.click();

        const domainInput = page.locator('input#domain');
        const answerInput = page.locator('input#answer');

        await expect(domainInput).toBeVisible({ timeout: 10000 });
        await expect(answerInput).toBeVisible();

        await domainInput.fill(ADD_REWRITE.domain);
        await answerInput.fill(ADD_REWRITE.answer);

        const saveButton = page.locator('button#save');
        await expect(saveButton).toBeVisible();
        await saveButton.click();

        await page
            .waitForSelector('button#save', { state: 'hidden', timeout: 5000 })
            .catch(() => {});

        await expectRewriteVisible(page, ADD_REWRITE);
    });

    test('should add a rewrite whose answer repeats the domain', async ({ page }) => {
        await removeRewriteIfPresent(page, SELF_REWRITE.domain);
        await openDnsRewritesPage(page);

        await page.getByTestId('add-rewrite').click();

        const domainInput = page.locator('input#domain');
        const answerInput = page.locator('input#answer');

        await expect(domainInput).toBeVisible({ timeout: 10000 });
        await domainInput.fill(SELF_REWRITE.domain);
        await answerInput.fill(SELF_REWRITE.answer);
        await answerInput.blur();

        await expect(
            page.locator('[data-testid="rewrite-answer-input-error"]'),
        ).toHaveCount(0);

        await page.locator('button#save').click();
        await page
            .waitForSelector('button#save', { state: 'hidden', timeout: 5000 })
            .catch(() => {});

        await expectRewriteVisible(page, SELF_REWRITE);
        await expect
            .poll(async () =>
                (await listRewrites(page)).some(
                    (rewrite) =>
                        rewrite.domain === SELF_REWRITE.domain &&
                        rewrite.answer === SELF_REWRITE.answer,
                ),
            )
            .toBe(true);

        await removeRewriteIfPresent(page, SELF_REWRITE.domain);
    });

    test('should toggle global rewrite switch in table header', async ({ page }) => {
        await openDnsRewritesPage(page);

        const globalToggleInput = page.locator('input#rewrite_global_enabled');
        await expect(globalToggleInput).toBeAttached();

        const initialState = await globalToggleInput.isChecked();

        await toggleGlobalRewrite(page, !initialState);
        await toggleGlobalRewrite(page, initialState);
    });

    test('should toggle individual rewrite', async ({ page }) => {
        await addRewriteViaApi(page, TOGGLE_REWRITE);
        await openDnsRewritesPage(page);

        const toggleId = `rewrite_${TOGGLE_REWRITE.domain}_${TOGGLE_REWRITE.answer}`;
        const individualToggleInput = page.locator(`input[id="${toggleId}"]`);
        const individualToggleLabel = page.locator(`label[for="${toggleId}"]`);

        await expect(individualToggleInput).toBeAttached();
        await expect(individualToggleLabel).toBeVisible();

        const initialState = await individualToggleInput.isChecked();

        await individualToggleLabel.click();
        await expect(individualToggleInput).not.toBeChecked();

        await individualToggleLabel.click();
        if (initialState) {
            await expect(individualToggleInput).toBeChecked();
        } else {
            await expect(individualToggleInput).not.toBeChecked();
        }
    });

    test('should toggle only the clicked rewrite when two share a domain', async ({ page }) => {
        await addRewriteViaApi(page, SHARED_DOMAIN_FIRST);

        const addSecondResponse = await page.request.post('/control/rewrite/add', {
            data: SHARED_DOMAIN_SECOND,
        });
        expect(addSecondResponse.ok()).toBeTruthy();

        await openDnsRewritesPage(page);

        const secondToggleId = `rewrite_${SHARED_DOMAIN_SECOND.domain}_${SHARED_DOMAIN_SECOND.answer}`;
        const secondToggleInput = page.locator(`input[id="${secondToggleId}"]`);
        const secondToggleLabel = page.locator(`label[for="${secondToggleId}"]`);

        await expect(secondToggleInput).toBeAttached();
        await expect(secondToggleLabel).toBeVisible({ timeout: 10_000 });

        await secondToggleLabel.click();

        await expect
            .poll(async () => {
                const rewrites = await listRewrites(page);

                return rewrites
                    .filter((rewrite) => rewrite.domain === SHARED_DOMAIN_FIRST.domain)
                    .map((rewrite) => `${rewrite.answer}:${rewrite.enabled}`)
                    .sort();
            })
            .toEqual([
                `${SHARED_DOMAIN_FIRST.answer}:true`,
                `${SHARED_DOMAIN_SECOND.answer}:false`,
            ]);
    });

    test('should update rewrite through ConfigureRewritesModal', async ({ page }) => {
        await removeRewriteIfPresent(page, UPDATED_REWRITE.domain);
        await addRewriteViaApi(page, SOURCE_REWRITE);
        await openDnsRewritesPage(page);

        const editButton = page.getByTestId(
            `edit-rewrite-${SOURCE_REWRITE.domain}-${SOURCE_REWRITE.answer}`,
        );

        await expect(editButton).toBeVisible({ timeout: 10_000 });
        await editButton.click();

        const domainInput = page.locator('input#domain');
        const answerInput = page.locator('input#answer');

        await expect(domainInput).toBeVisible({ timeout: 10000 });
        await expect(answerInput).toBeVisible();

        await domainInput.clear();
        await domainInput.fill(UPDATED_REWRITE.domain);

        await answerInput.clear();
        await answerInput.fill(UPDATED_REWRITE.answer);

        const saveButton = page.locator('button#save');
        await expect(saveButton).toBeVisible();
        await saveButton.click();

        await page
            .waitForSelector('button#save', { state: 'hidden', timeout: 5000 })
            .catch(() => {});

        await expectRewriteVisible(page, UPDATED_REWRITE);
    });

    test('should delete rewrite', async ({ page }) => {
        await addRewriteViaApi(page, DELETE_REWRITE);
        await openDnsRewritesPage(page);

        const deleteButton = page.getByTestId(
            `delete-rewrite-${DELETE_REWRITE.domain}-${DELETE_REWRITE.answer}`,
        );
        await expect(deleteButton).toBeVisible({ timeout: 10_000 });
        await deleteButton.click();

        // The row actions also match /delete/i, so target the dialog button.
        const confirmButton = page.getByTestId('rewrite-delete-confirm');
        await expect(confirmButton).toBeVisible({ timeout: 10000 });
        await confirmButton.click();

        await expect(page.getByText(DELETE_REWRITE.domain, { exact: true })).not.toBeVisible({
            timeout: 15_000,
        });
    });
});
