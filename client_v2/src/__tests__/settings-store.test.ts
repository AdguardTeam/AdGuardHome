import { beforeEach, describe, expect, it, vi } from 'vitest';

const { mocks, capturedUndo } = vi.hoisted(() => {
    const capturedUndo: { current?: () => Promise<void> } = {};

    const mocks = {
        safebrowsingStatus: vi.fn(),
        safebrowsingSettings: vi.fn(),
        parentalStatus: vi.fn(),
        parentalSettings: vi.fn(),
        safesearchStatus: vi.fn(),
        safesearchSettings: vi.fn(),
        testUpstreamDNS: vi.fn(),
        addSuccessToast: vi.fn(),
        addErrorToast: vi.fn(),
        addWarningToast: vi.fn(),
        createUndoToast: vi.fn(
            (message: string, actionLabel: string, onUndo: () => Promise<void>) => {
                capturedUndo.current = onUndo;
                return { message, actionLabel, undoId: 'test-undo-id' };
            },
        ),
    };

    return { mocks, capturedUndo };
});

vi.mock('panel/api/generated', () => ({
    safebrowsingStatus: mocks.safebrowsingStatus,
    safebrowsingSettings: mocks.safebrowsingSettings,
    parentalStatus: mocks.parentalStatus,
    parentalSettings: mocks.parentalSettings,
    safesearchStatus: mocks.safesearchStatus,
    safesearchSettings: mocks.safesearchSettings,
    testUpstreamDNS: mocks.testUpstreamDNS,
}));

vi.mock('panel/stores/toasts', () => ({
    addSuccessToast: mocks.addSuccessToast,
    addErrorToast: mocks.addErrorToast,
    addWarningToast: mocks.addWarningToast,
    createUndoToast: mocks.createUndoToast,
}));

vi.mock('panel/common/intl', () => ({
    default: {
        getMessage: (key: string) => key,
    },
}));

import {
    disableParental,
    disableSafeBrowsing,
    disableSafeSearch,
    initSettings,
    settingsState,
    testUpstreamWithFormValues,
} from 'panel/stores/settings';
import { resetStore } from 'panel/__tests__/helpers/resetStore';

const triggerUndo = async () => {
    if (!capturedUndo.current) {
        throw new Error('Undo callback was not registered');
    }
    await capturedUndo.current();
};

const seedSafeSearchConfig = {
    enabled: true,
    google: true,
    bing: false,
    youtube: true,
};

beforeEach(async () => {
    vi.clearAllMocks();
    capturedUndo.current = undefined;

    mocks.safebrowsingStatus.mockResolvedValue({ enabled: true });
    mocks.parentalStatus.mockResolvedValue({ enabled: true });
    mocks.safesearchStatus.mockResolvedValue(seedSafeSearchConfig);
    mocks.safesearchSettings.mockResolvedValue(undefined);

    await initSettings();
});

describe('disableSafeBrowsing', () => {
    it('disables safebrowsing, updates state, and offers undo', async () => {
        const result = await disableSafeBrowsing();

        expect(mocks.safebrowsingSettings).toHaveBeenCalledWith({ enabled: false });
        expect(settingsState.settingsList.safebrowsing.enabled).toBe(false);
        expect(mocks.createUndoToast).toHaveBeenCalledWith(
            'user_rules_browsing_security_disabled',
            'notify_undo',
            expect.any(Function),
        );
        expect(mocks.addSuccessToast).toHaveBeenCalled();
        expect(result).toBe(true);
    });

    it('undo re-enables safebrowsing and restores state', async () => {
        await disableSafeBrowsing();

        await triggerUndo();

        expect(mocks.safebrowsingSettings).toHaveBeenLastCalledWith({ enabled: true });
        expect(settingsState.settingsList.safebrowsing.enabled).toBe(true);
    });

    it('returns false and shows an error toast on failure', async () => {
        mocks.safebrowsingSettings.mockRejectedValueOnce(new Error('Network error'));

        const result = await disableSafeBrowsing();

        expect(result).toBe(false);
        expect(mocks.addErrorToast).toHaveBeenCalled();
        expect(settingsState.settingsList.safebrowsing.enabled).toBe(true);
    });
});

describe('disableParental', () => {
    it('disables parental control, updates state, and offers undo', async () => {
        const result = await disableParental();

        expect(mocks.parentalSettings).toHaveBeenCalledWith({ enabled: false });
        expect(settingsState.settingsList.parental.enabled).toBe(false);
        expect(mocks.createUndoToast).toHaveBeenCalledWith(
            'user_rules_parental_control_disabled',
            'notify_undo',
            expect.any(Function),
        );
        expect(mocks.addSuccessToast).toHaveBeenCalled();
        expect(result).toBe(true);
    });

    it('undo re-enables parental control and restores state', async () => {
        await disableParental();

        await triggerUndo();

        expect(mocks.parentalSettings).toHaveBeenLastCalledWith({ enabled: true });
        expect(settingsState.settingsList.parental.enabled).toBe(true);
    });

    it('returns false and shows an error toast on failure', async () => {
        mocks.parentalSettings.mockRejectedValueOnce(new Error('Network error'));

        const result = await disableParental();

        expect(result).toBe(false);
        expect(mocks.addErrorToast).toHaveBeenCalled();
        expect(settingsState.settingsList.parental.enabled).toBe(true);
    });
});

describe('disableSafeSearch', () => {
    it('disables via settings API preserving provider flags', async () => {
        const result = await disableSafeSearch();

        expect(mocks.safesearchSettings).toHaveBeenCalledWith({
            ...seedSafeSearchConfig,
            enabled: false,
        });
        expect(settingsState.settingsList.safesearch).toEqual({
            ...seedSafeSearchConfig,
            enabled: false,
        });
        expect(mocks.createUndoToast).toHaveBeenCalledWith(
            'user_rules_safe_search_disabled',
            'notify_undo',
            expect.any(Function),
        );
        expect(mocks.addSuccessToast).toHaveBeenCalled();
        expect(result).toBe(true);
    });

    it('undo restores the full config including provider flags', async () => {
        await disableSafeSearch();

        await triggerUndo();

        expect(mocks.safesearchSettings).toHaveBeenLastCalledWith(seedSafeSearchConfig);
        expect(settingsState.settingsList.safesearch).toEqual(seedSafeSearchConfig);
    });

    it('returns false and shows an error toast on failure', async () => {
        mocks.safesearchSettings.mockRejectedValueOnce(new Error('Network error'));

        const result = await disableSafeSearch();

        expect(result).toBe(false);
        expect(mocks.addErrorToast).toHaveBeenCalled();
        expect(settingsState.settingsList.safesearch).toEqual(seedSafeSearchConfig);
    });
});

describe('testUpstreamWithFormValues', () => {
    const formValues = {
        bootstrap_dns: '1.1.1.1',
        upstream_dns: 'https://cloudflare-dns.com/dns-query',
        local_ptr_upstreams: '',
        fallback_dns: '',
    };

    it('warns instead of reporting success when an upstream file is configured', async () => {
        mocks.testUpstreamDNS.mockResolvedValueOnce({});

        await testUpstreamWithFormValues(formValues, '/etc/upstreams');

        expect(mocks.testUpstreamDNS).toHaveBeenCalledWith({
            bootstrap_dns: ['1.1.1.1'],
            private_upstream: [],
            fallback_dns: [],
        });
        expect(mocks.addWarningToast).toHaveBeenCalledWith({
            error: 'dns_test_upstream_file_skipped_toast',
        });
        expect(mocks.addSuccessToast).not.toHaveBeenCalled();
    });

    it('still checks fallback and private servers and warns when an upstream file is configured', async () => {
        mocks.testUpstreamDNS.mockResolvedValueOnce({ fallback: 'OK', private: 'OK' });

        await testUpstreamWithFormValues(
            {
                ...formValues,
                local_ptr_upstreams: '192.168.1.1',
                fallback_dns: '9.9.9.9\n149.112.112.112',
            },
            '/etc/upstreams',
        );

        expect(mocks.testUpstreamDNS).toHaveBeenCalledWith({
            bootstrap_dns: ['1.1.1.1'],
            private_upstream: ['192.168.1.1'],
            fallback_dns: ['9.9.9.9', '149.112.112.112'],
        });
        expect(mocks.addWarningToast).toHaveBeenCalledWith({
            error: 'dns_test_upstream_file_skipped_toast',
        });
        expect(mocks.addErrorToast).not.toHaveBeenCalled();
        expect(mocks.addSuccessToast).not.toHaveBeenCalled();
    });

    it('reports a failing fallback server and the skipped upstream file', async () => {
        mocks.testUpstreamDNS.mockResolvedValueOnce({
            fallback: 'WARNING: server did not respond',
        });

        await testUpstreamWithFormValues(formValues, '/etc/upstreams');

        expect(mocks.addErrorToast).toHaveBeenCalledWith({
            error: 'dns_test_warning_toast',
        });
        expect(mocks.addWarningToast).toHaveBeenCalledWith({
            error: 'dns_test_upstream_file_skipped_toast',
        });
        expect(mocks.addSuccessToast).not.toHaveBeenCalled();
    });

    it('reports success when no upstream file is configured', async () => {
        mocks.testUpstreamDNS.mockResolvedValueOnce({ upstream: 'OK' });

        await testUpstreamWithFormValues(formValues);

        expect(mocks.addSuccessToast).toHaveBeenCalledWith('dns_test_ok_toast');
        expect(mocks.addWarningToast).not.toHaveBeenCalled();
    });

    it('does not report success when an upstream responds with a warning', async () => {
        mocks.testUpstreamDNS.mockResolvedValueOnce({
            upstream: 'WARNING: server did not respond',
        });

        await testUpstreamWithFormValues(formValues);

        expect(mocks.addErrorToast).toHaveBeenCalledWith({
            error: 'dns_test_warning_toast',
        });
        expect(mocks.addSuccessToast).not.toHaveBeenCalled();
        expect(mocks.addWarningToast).not.toHaveBeenCalled();
    });

    it('does not report success when the response contains no tested upstreams', async () => {
        mocks.testUpstreamDNS.mockResolvedValueOnce({});

        await testUpstreamWithFormValues(formValues);

        expect(mocks.addSuccessToast).not.toHaveBeenCalled();
        expect(mocks.addWarningToast).not.toHaveBeenCalled();
        expect(mocks.addErrorToast).not.toHaveBeenCalled();
    });

    it('does not report success for comment-only upstreams', async () => {
        mocks.testUpstreamDNS.mockResolvedValueOnce({});

        await testUpstreamWithFormValues({
            ...formValues,
            upstream_dns: '# comment\n! comment',
        });

        expect(mocks.testUpstreamDNS).toHaveBeenCalledWith(
            expect.objectContaining({ upstream_dns: [] }),
        );
        expect(mocks.addSuccessToast).not.toHaveBeenCalled();
    });
});

describe('initSettings — initialized flag', () => {
    it('marks initialized after a successful request', async () => {
        resetStore(settingsState, { initialized: false });

        await initSettings();

        expect(settingsState.initialized).toBe(true);
    });

    it('marks initialized after a failed request so the loader cannot get stuck', async () => {
        resetStore(settingsState, { initialized: false });
        mocks.safebrowsingStatus.mockRejectedValue(new Error('Network error'));

        await initSettings();

        expect(settingsState.initialized).toBe(true);
        expect(mocks.addErrorToast).toHaveBeenCalled();
    });
});
