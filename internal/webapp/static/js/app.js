// Link19 WebApp - Sprint 2.5 AAA Polish
(function() {
    'use strict';

    // ============================================
    // API ERROR CLASS (with code for premium checks)
    // ============================================
    class APIError extends Error {
        constructor(message, code) {
            super(message);
            this.name = 'APIError';
            this.code = code;
        }
    }

    // ============================================
    // REQUEST MODULE (AbortController + Retry)
    // ============================================
    const Request = {
        controllers: new Map(),

        async request(endpoint, options = {}) {
            const {
                key = endpoint,
                retry = 2,
                retryDelay = 1000,
                ...fetchOptions
            } = options;

            // Abort previous request with same key
            if (this.controllers.has(key)) {
                this.controllers.get(key).abort();
            }

            const controller = new AbortController();
            this.controllers.set(key, controller);

            const headers = {
                'Content-Type': 'application/json',
                'X-Telegram-Init-Data': TG.getInitData(),
                ...fetchOptions.headers
            };

            let lastError;
            for (let attempt = 0; attempt <= retry; attempt++) {
                try {
                    const response = await window.fetch(`/webapp/api${endpoint}`, {
                        ...fetchOptions,
                        headers,
                        signal: controller.signal
                    });

                    this.controllers.delete(key);

                    if (!response.ok) {
                        if (response.status === 401) {
                            showAuthError();
                            throw new Error('Unauthorized');
                        }
                        if (response.status === 429) {
                            const retryAfter = response.headers.get('Retry-After') || '10';
                            UI.toast(`Слишком много запросов. Подождите ${retryAfter} сек`, { type: 'warning' });
                            throw new Error('Rate limited');
                        }
                        // Read error message and code from JSON response body
                        try {
                            const errorJson = await response.json();
                            const errCode = errorJson.error?.code || null;
                            const errMsg = errorJson.error?.message || `HTTP ${response.status}`;
                            throw new APIError(errMsg, errCode);
                        } catch (parseErr) {
                            if (parseErr.name === 'APIError') {
                                throw parseErr; // Re-throw if it's our API error
                            }
                            throw new APIError(`HTTP ${response.status}`, null);
                        }
                    }

                    if (response.status === 204) return null;

                    // Parse unified JSON response format
                    const json = await response.json();

                    // Handle new {success, data, error} format
                    if (typeof json.success === 'boolean') {
                        if (json.success) {
                            return json.data;
                        } else {
                            throw new APIError(
                                json.error?.message || 'Неизвестная ошибка',
                                json.error?.code || null
                            );
                        }
                    }

                    // Fallback for endpoints that don't use new format yet
                    return json;

                } catch (err) {
                    lastError = err;
                    if (err.name === 'AbortError') throw err;
                    if (attempt < retry && !['Unauthorized', 'Rate limited'].includes(err.message)) {
                        await sleep(retryDelay * (attempt + 1));
                    } else {
                        break;
                    }
                }
            }

            this.controllers.delete(key);
            throw lastError;
        },

        get(endpoint, options) {
            return this.request(endpoint, { method: 'GET', ...options });
        },

        post(endpoint, data, options) {
            return this.request(endpoint, {
                method: 'POST',
                body: data ? JSON.stringify(data) : undefined,
                ...options
            });
        },

        delete(endpoint, options) {
            return this.request(endpoint, { method: 'DELETE', ...options });
        },

        patch(endpoint, data, options) {
            return this.request(endpoint, {
                method: 'PATCH',
                body: data ? JSON.stringify(data) : undefined,
                ...options
            });
        },

        put(endpoint, data, options) {
            return this.request(endpoint, {
                method: 'PUT',
                body: data ? JSON.stringify(data) : undefined,
                ...options
            });
        },

        abortAll() {
            for (const controller of this.controllers.values()) {
                controller.abort();
            }
            this.controllers.clear();
        }
    };

    function sleep(ms) {
        return new Promise(resolve => setTimeout(resolve, ms));
    }

    // ============================================
    // ROUTER MODULE (Hash Routing)
    // ============================================
    const Router = {
        currentRoute: null,
        currentParams: null,

        routes: {
            '/overview': { tab: 'overview', backButton: false },
            '/links': { tab: 'links', backButton: false },
            '/links/:code': { modal: 'linkStats', backButton: true },
            '/create': { modal: 'createLink', backButton: true },
            '/campaigns': { tab: 'campaigns', backButton: false },
            '/settings': { tab: 'settings', backButton: true }
        },

        init() {
            window.addEventListener('hashchange', () => this.handleRoute());
            window.addEventListener('popstate', () => this.handleRoute());

            // Set initial route if no hash
            if (!location.hash) {
                this.navigate('/overview', true);
            } else {
                this.handleRoute();
            }
        },

        navigate(path, replace = false) {
            const method = replace ? 'replaceState' : 'pushState';
            history[method](null, '', '#' + path);
            this.handleRoute();
        },

        handleRoute() {
            const hash = location.hash.slice(1) || '/overview';

            // Abort in-flight requests when switching views
            Request.abortAll();

            // Match route
            const { route, params } = this.matchRoute(hash);
            if (!route) {
                this.navigate('/overview', true);
                return;
            }

            this.currentRoute = hash;
            this.currentParams = params;

            const config = this.routes[route];

            // Update BackButton
            if (config.backButton) {
                TG.showBackButton();
            } else {
                TG.hideBackButton();
            }

            // Handle navigation
            if (config.tab) {
                this.switchTab(config.tab);
                TG.updateMainButton(config.tab);
            }

            if (config.modal === 'linkStats' && params.code) {
                openLinkStats(params.code);
            }
            if (config.modal === 'createLink') {
                openCreateModal();
            }
        },

        matchRoute(path) {
            for (const [pattern, config] of Object.entries(this.routes)) {
                const params = this.extractParams(pattern, path);
                if (params !== null) {
                    return { route: pattern, params };
                }
            }
            return { route: null, params: {} };
        },

        extractParams(pattern, path) {
            const patternParts = pattern.split('/');
            const pathParts = path.split('/');

            if (patternParts.length !== pathParts.length) return null;

            const params = {};
            for (let i = 0; i < patternParts.length; i++) {
                if (patternParts[i].startsWith(':')) {
                    params[patternParts[i].slice(1)] = pathParts[i];
                } else if (patternParts[i] !== pathParts[i]) {
                    return null;
                }
            }
            return params;
        },

        switchTab(tabId) {
            // Update tab buttons
            $$('.tab').forEach(t => t.classList.remove('active'));
            const activeTab = $(`.tab[data-tab="${tabId}"]`);
            if (activeTab) activeTab.classList.add('active');

            // Update content
            $$('.tab-content').forEach(c => c.classList.remove('active'));
            const content = $(`#${tabId}`);
            if (content) content.classList.add('active');

            // Haptic feedback on tab switch
            TG.haptic.selection();

            // Load data if needed
            if (tabId === 'links' && state.links.length === 0) {
                loadLinks();
            }
            if (tabId === 'campaigns') {
                loadCampaigns();
            }
            if (tabId === 'settings') {
                loadSettings();
            }
        },

        back() {
            history.back();
        }
    };

    // ============================================
    // TG MODULE (Telegram WebApp API)
    // ============================================
    const TG = {
        tg: window.Telegram?.WebApp,

        init() {
            if (!this.tg) return;

            this.tg.ready();

            // Initialize Telegram Mini Apps Analytics (required for Apps Center)
            if (window.telegramAnalytics) {
                try {
                    telegramAnalytics.init({
                        appName: 'link19',
                        debug: false
                    });
                    console.log('[Link19] Telegram Analytics initialized');
                } catch (e) {
                    console.warn('[Link19] Analytics init error:', e);
                }
            }

            // Detect desktop by screen width (mobile phones are < 500px wide)
            const platform = (this.tg.platform || '').toLowerCase();
            const isWideScreen = window.innerWidth > 500;

            console.log('[Link19] platform:', platform, 'width:', window.innerWidth, 'isWide:', isWideScreen);

            // Only expand/fullscreen on narrow screens (real mobile phones)
            if (!isWideScreen) {
                this.tg.expand();
                if (this.tg.requestFullscreen) {
                    this.tg.requestFullscreen();
                }
            }

            // Initialize BackButton
            this.initBackButton();

            // Initialize theme
            this.syncTheme();
            this.tg.onEvent('themeChanged', () => this.syncTheme());
        },

        getInitData() {
            return this.tg?.initData || '';
        },

        hasValidAuth() {
            return this.tg && this.tg.initData && this.tg.initData.length > 0;
        },

        // BackButton
        initBackButton() {
            if (!this.tg?.BackButton) return;
            this.tg.BackButton.onClick(() => Router.back());
        },

        showBackButton() {
            this.tg?.BackButton?.show();
        },

        hideBackButton() {
            this.tg?.BackButton?.hide();
        },

        // MainButton
        mainButtonHandler: null,

        updateMainButton(context) {
            if (!this.tg?.MainButton) return;

            const mb = this.tg.MainButton;

            // Remove previous handler
            if (this.mainButtonHandler) {
                mb.offClick(this.mainButtonHandler);
                this.mainButtonHandler = null;
            }

            switch (context) {
                case 'links':
                    mb.setText('+ Создать ссылку');
                    this.mainButtonHandler = () => {
                        this.haptic.impact('medium');
                        Router.navigate('/create');
                    };
                    mb.onClick(this.mainButtonHandler);
                    mb.show();
                    break;

                case 'linkDetails':
                    mb.setText('Поделиться');
                    this.mainButtonHandler = () => {
                        if (state.currentLinkData?.short_url) {
                            copyToClipboard(state.currentLinkData.short_url);
                        }
                    };
                    mb.onClick(this.mainButtonHandler);
                    mb.show();
                    break;

                default:
                    mb.hide();
            }
        },

        // Theme Sync
        syncTheme() {
            if (!this.tg?.themeParams) return;

            const tp = this.tg.themeParams;
            const root = document.documentElement;

            const mapping = {
                'bg_color': '--bg-primary',
                'secondary_bg_color': '--bg-secondary',
                'text_color': '--text-primary',
                'hint_color': '--text-secondary',
                'button_color': '--accent',
                'button_text_color': '--accent-text',
                'destructive_text_color': '--danger'
            };

            for (const [tgKey, cssVar] of Object.entries(mapping)) {
                if (tp[tgKey]) {
                    root.style.setProperty(cssVar, tp[tgKey]);
                }
            }

            // Set color scheme attribute
            root.setAttribute('data-theme', this.tg.colorScheme || 'dark');
        },

        // HapticFeedback
        haptic: {
            impact(style = 'medium') {
                window.Telegram?.WebApp?.HapticFeedback?.impactOccurred(style);
            },
            notification(type) {
                window.Telegram?.WebApp?.HapticFeedback?.notificationOccurred(type);
            },
            selection() {
                window.Telegram?.WebApp?.HapticFeedback?.selectionChanged();
            }
        },

        // Native dialogs
        showAlert(message) {
            if (this.tg) {
                this.tg.showAlert(message);
            } else {
                alert(message);
            }
        },

        showConfirm(message) {
            return new Promise(resolve => {
                if (this.tg) {
                    this.tg.showConfirm(message, resolve);
                } else {
                    resolve(confirm(message));
                }
            });
        }
    };

    // ============================================
    // UI MODULE (Toast, Loading, Modal)
    // ============================================
    const UI = {
        toastContainer: null,

        init() {
            // Create toast container
            this.toastContainer = document.createElement('div');
            this.toastContainer.className = 'toast-container';
            document.body.appendChild(this.toastContainer);
        },

        toast(message, options = {}) {
            const {
                type = 'info',
                duration = 3000,
                action = null
            } = options;

            const toast = document.createElement('div');
            toast.className = `toast toast-${type} show`;

            const icons = {
                success: '✓',
                error: '✕',
                warning: '⚠',
                info: 'ℹ'
            };

            toast.innerHTML = `
                <span class="toast-icon">${icons[type] || ''}</span>
                <span class="toast-message">${message}</span>
                ${action ? `<button class="toast-action">${action.label}</button>` : ''}
            `;

            if (action) {
                toast.querySelector('.toast-action').addEventListener('click', () => {
                    action.handler();
                    this.dismissToast(toast);
                });
            }

            this.toastContainer.appendChild(toast);

            // Haptic feedback based on type
            if (type === 'success') TG.haptic.notification('success');
            if (type === 'error') TG.haptic.notification('error');
            if (type === 'warning') TG.haptic.notification('warning');

            // Auto-dismiss
            const timeoutId = setTimeout(() => this.dismissToast(toast), duration);
            toast.dataset.timeoutId = timeoutId;

            return toast;
        },

        dismissToast(toast) {
            clearTimeout(parseInt(toast.dataset.timeoutId));
            toast.classList.remove('show');
            setTimeout(() => toast.remove(), 300);
        },

        // Loading with optional skeleton
        showLoading(options = {}) {
            const { skeleton = false, target = null } = options;

            if (skeleton && target) {
                target.innerHTML = this.getSkeletonHTML();
                return;
            }

            $('#loading').classList.add('show');
        },

        hideLoading() {
            $('#loading').classList.remove('show');
        },

        getSkeletonHTML(count = 5) {
            return `
                <div class="skeleton-list">
                    ${Array(count).fill(`
                        <div class="skeleton-item">
                            <div class="skeleton-line w-60"></div>
                            <div class="skeleton-line w-80"></div>
                            <div class="skeleton-line w-40"></div>
                        </div>
                    `).join('')}
                </div>
            `;
        },

        // Modal
        closeModal() {
            $('#linkModal').classList.remove('show');
            state.currentLink = null;

            // Update MainButton
            TG.updateMainButton(Router.currentRoute?.startsWith('/links') ? 'links' : null);

            // Navigate back to links
            if (location.hash.includes('/links/')) {
                Router.navigate('/links');
            }
        }
    };

    // ============================================
    // STATE
    // ============================================
    const state = {
        links: [],
        offset: 0,
        limit: 20,
        total: 0,
        currentPage: 1,
        search: '',
        statusFilter: '',
        sortBy: 'created',
        tagFilter: '',
        period: 'week',
        currentLink: null,
        currentLinkData: null, // Full link data for edit
        editingLink: null,
        pendingDelete: null,
        events: [],
        unreadEvents: 0,
        tags: [],
        settings: null,
        renderedCount: 0,
        charts: {
            clicks: null,
            platform: null
        },
        // All events modal state
        allEvents: {
            events: [],
            cursor: null,
            hasMore: false
        }
    };

    // Load saved filters from localStorage
    function loadSavedFilters() {
        try {
            const saved = localStorage.getItem('link19_filters');
            if (saved) {
                const filters = JSON.parse(saved);
                state.statusFilter = filters.status || '';
                state.sortBy = filters.sort || 'created';
                state.period = filters.period || 'week';
                state.tagFilter = filters.tag || '';
            }
        } catch (e) {
            // localStorage not available
        }
    }

    // Save filters to localStorage
    function saveFilters() {
        try {
            localStorage.setItem('link19_filters', JSON.stringify({
                status: state.statusFilter,
                sort: state.sortBy,
                period: state.period,
                tag: state.tagFilter
            }));
        } catch (e) {
            // localStorage not available
        }
    }

    // ============================================
    // HELPERS
    // ============================================
    function $(selector) {
        return document.querySelector(selector);
    }

    function $$(selector) {
        return document.querySelectorAll(selector);
    }

    function showLoading() {
        UI.showLoading();
    }

    function hideLoading() {
        UI.hideLoading();
    }

    function showError(message) {
        UI.toast(message, { type: 'error' });
    }

    function showAuthError() {
        const app = $('#app');
        app.innerHTML = `
            <div class="auth-error">
                <div class="auth-error-icon">🔒</div>
                <h2>Требуется авторизация</h2>
                <p>Для просмотра статистики откройте это приложение через кнопку в Telegram боте.</p>
                <a href="https://t.me/link19_bot" class="btn btn-primary">Открыть бота</a>
            </div>
        `;
        hideLoading();
    }

    // Handle API errors, showing subscription button for premium-related errors
    function handleAPIError(error, fallbackMessage = 'Произошла ошибка') {
        const isPremiumError = error.code === 'PREMIUM_REQUIRED' || error.code === 'LIMIT_EXCEEDED';

        if (isPremiumError) {
            UI.toast(error.message || fallbackMessage, {
                type: 'warning',
                duration: 6000,
                action: {
                    label: 'Premium 💎',
                    handler: openSubscription
                }
            });
        } else {
            UI.toast(error.message || fallbackMessage, { type: 'error' });
        }
    }

    // Show premium modal
    function openSubscription() {
        TG.haptic.impact('medium');
        showPremiumModal();
    }

    // Premium modal functions
    function showPremiumModal() {
        $('#premiumModal').classList.add('active');
    }

    function hidePremiumModal() {
        $('#premiumModal').classList.remove('active');
    }

    function buyPremium(plan) {
        TG.haptic.impact('heavy');
        hidePremiumModal();
        // Open bot with specific plan callback
        const startParam = plan === 'yearly' ? 'pay_yearly' : 'pay_monthly';
        if (TG.tg?.openTelegramLink) {
            TG.tg.openTelegramLink(`https://t.me/link19_bot?start=${startParam}`);
        } else {
            window.open(`https://t.me/link19_bot?start=${startParam}`, '_blank');
        }
    }

    function copyToClipboard(text) {
        navigator.clipboard.writeText(text).then(() => {
            TG.haptic.impact('medium');
            UI.toast('Скопировано!', { type: 'success', duration: 2000 });
        }).catch(() => {
            UI.toast('Не удалось скопировать', { type: 'error' });
        });
    }

    function formatNumber(num) {
        if (num >= 1000000) {
            return (num / 1000000).toFixed(1) + 'M';
        }
        if (num >= 1000) {
            return (num / 1000).toFixed(1) + 'K';
        }
        return num.toString();
    }

    function formatDate(dateStr) {
        const date = new Date(dateStr);
        return date.toLocaleDateString('ru-RU', { day: 'numeric', month: 'short' });
    }

    // Tab switching - now handled by Router
    function initTabs() {
        $$('.tab').forEach(tab => {
            tab.addEventListener('click', () => {
                const tabId = tab.dataset.tab;
                // Navigate via Router instead of direct DOM manipulation
                Router.navigate('/' + tabId);
            });
        });
    }

    // Overview
    async function loadOverview() {
        try {
            showLoading();
            const data = await Request.get(`/overview?period=${state.period}`);

            $('#totalLinks').textContent = formatNumber(data.total_links);
            $('#totalClicks').textContent = formatNumber(data.total_clicks);

            // Update subscription display
            updateSubscriptionDisplay(data.subscription);

            // Update unread events count
            state.unreadEvents = data.unread_events || 0;
            updateEventsBadge();

            // Load top links and recent events in parallel
            await Promise.all([
                loadTopLinks(),
                loadRecentEvents()
            ]);
        } catch (error) {
            console.error('Failed to load overview:', error);
        } finally {
            hideLoading();
        }
    }

    // Update subscription display
    function updateSubscriptionDisplay(subscription) {
        const subType = subscription?.type || 'free';
        const expiresAt = subscription?.expires_at;
        const card = $('#subCard');
        const typeEl = $('#subType');
        const expiresEl = $('#subExpires');

        if (!card || !typeEl) return;

        // Clear previous classes
        card.classList.remove('free', 'expiring');

        // Map subscription types to display names
        const typeNames = {
            'free': 'Free',
            'monthly': 'Monthly',
            'yearly': 'Yearly',
            'lifetime': 'lifetime'
        };

        typeEl.textContent = typeNames[subType] || subType;

        if (subType === 'free') {
            card.classList.add('free');
            if (expiresEl) expiresEl.textContent = '';
        } else if (subType === 'lifetime') {
            // Lifetime doesn't expire
            if (expiresEl) expiresEl.textContent = '';
        } else if (expiresAt) {
            const expires = new Date(expiresAt);
            const now = new Date();
            const daysLeft = Math.ceil((expires - now) / (1000 * 60 * 60 * 24));

            if (daysLeft <= 7 && daysLeft > 0) {
                card.classList.add('expiring');
                if (expiresEl) expiresEl.textContent = `${daysLeft} ${pluralize(daysLeft, 'день', 'дня', 'дней')}`;
            } else if (daysLeft <= 0) {
                card.classList.add('free');
                typeEl.textContent = 'Expired';
                if (expiresEl) expiresEl.textContent = '';
            } else {
                if (expiresEl) expiresEl.textContent = `до ${formatSubDate(expires)}`;
            }
        }
    }

    // Pluralize Russian words
    function pluralize(n, one, few, many) {
        const mod10 = n % 10;
        const mod100 = n % 100;
        if (mod100 >= 11 && mod100 <= 19) return many;
        if (mod10 === 1) return one;
        if (mod10 >= 2 && mod10 <= 4) return few;
        return many;
    }

    // Format date as "DD.MM" for subscription display
    function formatSubDate(date) {
        const d = date.getDate().toString().padStart(2, '0');
        const m = (date.getMonth() + 1).toString().padStart(2, '0');
        return `${d}.${m}`;
    }

    // Update events badge
    function updateEventsBadge() {
        const badge = $('#eventsBadge');
        if (badge) {
            if (state.unreadEvents > 0) {
                badge.textContent = state.unreadEvents > 99 ? '99+' : state.unreadEvents;
                badge.style.display = 'inline-block';
            } else {
                badge.style.display = 'none';
            }
        }
    }

    // Load recent events for overview
    async function loadRecentEvents() {
        try {
            const data = await Request.get('/events?limit=5');
            state.events = data.events || [];
            state.unreadEvents = data.unread_count || 0;

            const container = $('#recentEvents');
            if (!container) return;

            if (state.events.length === 0) {
                container.innerHTML = '<div class="empty-state small">Нет событий</div>';
                return;
            }

            container.innerHTML = state.events.map(event => createEventItem(event)).join('');
            attachEventActionHandlers();
            updateEventsBadge();
        } catch (error) {
            console.error('Failed to load events:', error);
        }
    }

    // Open events modal
    function openEventsModal() {
        const modal = $('#eventsModal');
        if (!modal) return;

        // Reset state
        state.allEvents = { events: [], cursor: null, hasMore: false };

        modal.classList.add('show');
        TG.showBackButton();

        // Load events
        loadAllEvents();

        // Mark events as read
        markEventsRead();
    }

    // Close events modal
    function closeEventsModal() {
        const modal = $('#eventsModal');
        if (modal) modal.classList.remove('show');

        // Refresh overview to update badge
        loadRecentEvents();
    }

    // Load all events with cursor pagination
    async function loadAllEvents(append = false) {
        try {
            if (!append) {
                $('#allEventsList').innerHTML = UI.getSkeletonHTML(5);
            }

            const params = new URLSearchParams({ limit: '20' });
            if (state.allEvents.cursor) {
                params.set('cursor', state.allEvents.cursor);
            }

            const data = await Request.get(`/events?${params}`);

            if (append) {
                state.allEvents.events = [...state.allEvents.events, ...(data.events || [])];
            } else {
                state.allEvents.events = data.events || [];
            }

            state.allEvents.cursor = data.next_cursor || null;
            state.allEvents.hasMore = !!data.next_cursor;

            renderAllEvents();
            updateLoadMoreEvents();
        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to load all events:', error);
            }
        }
    }

    // Render all events in modal
    function renderAllEvents() {
        const container = $('#allEventsList');
        const emptyEl = $('#eventsEmpty');

        if (state.allEvents.events.length === 0) {
            container.innerHTML = '';
            if (emptyEl) emptyEl.style.display = 'block';
            return;
        }

        if (emptyEl) emptyEl.style.display = 'none';
        container.innerHTML = state.allEvents.events.map(event => createEventItem(event)).join('');
        attachEventActionHandlers();

        // Attach click handlers to navigate to link stats
        container.querySelectorAll('.event-item[data-code]').forEach(item => {
            const code = item.dataset.code;
            if (code) {
                item.addEventListener('click', () => {
                    closeEventsModal();
                    Router.navigate(`/links/${code}`);
                });
            }
        });
    }

    // Update load more events button
    function updateLoadMoreEvents() {
        const loadMoreEl = $('#loadMoreEvents');
        if (loadMoreEl) {
            loadMoreEl.style.display = state.allEvents.hasMore ? 'block' : 'none';
        }
    }

    // Initialize events modal
    function initEventsModal() {
        // View all link
        const viewAllBtn = $('#viewAllEvents');
        if (viewAllBtn) {
            viewAllBtn.addEventListener('click', (e) => {
                e.preventDefault();
                openEventsModal();
            });
        }

        // Close button
        const closeBtn = $('#closeEventsModal');
        if (closeBtn) {
            closeBtn.addEventListener('click', closeEventsModal);
        }

        // Close on backdrop click
        const modal = $('#eventsModal');
        if (modal) {
            modal.addEventListener('click', (e) => {
                if (e.target === modal) closeEventsModal();
            });
        }

        // Load more button
        const loadMoreBtn = $('#loadMoreEventsBtn');
        if (loadMoreBtn) {
            loadMoreBtn.addEventListener('click', () => {
                loadAllEvents(true);
            });
        }
    }

    // Create event item HTML
    function createEventItem(event) {
        const icons = {
            // Link lifecycle
            created: '✨',
            updated: '✏️',
            deleted: '🗑️',
            restored: '♻️',
            expired: '⏰',
            expiring: '⚠️',
            // Traffic & Analytics
            first_click: '🎉',
            milestone: '🎯',
            spike: '🚀',
            geo_new: '🌍',
            ref_new: '📢',
            smartlink: '🔀',
            // Security
            security: '🛡️',
            unblocked: '✅',
            bot: '🤖',
            suspicious: '⚠️',
            // Account
            limit_warn: '📊'
        };
        const icon = icons[event.event_type] || '📌';
        const severityClass = event.severity === 3 ? 'critical' : event.severity === 2 ? 'warn' : 'info';
        const readClass = event.is_read ? 'read' : 'unread';

        // Build actions HTML
        const actionsHTML = event.actions?.length
            ? `<div class="event-actions">
                 ${event.actions.map(a =>
                     a.url
                         ? `<a href="${a.url}" class="event-action-btn">${a.label}</a>`
                         : `<button class="event-action-btn" data-action="${a.action}" data-code="${event.short_code}">${a.label}</button>`
                 ).join('')}
               </div>`
            : '';

        return `
            <div class="event-item ${severityClass} ${readClass}" data-code="${event.short_code || ''}">
                <span class="event-icon">${icon}</span>
                <div class="event-content">
                    <div class="event-title">${event.title}</div>
                    <div class="event-time">${formatRelativeTime(event.created_at)}</div>
                    ${actionsHTML}
                </div>
            </div>
        `;
    }

    // Handle event action button clicks
    function handleEventAction(action, shortCode) {
        switch (action) {
            case 'stats':
            case 'sources':
            case 'geo':
                // Navigate to link modal
                if (shortCode) {
                    showLinkStats(shortCode);
                }
                break;
            case 'export':
                // Export link data
                if (shortCode) {
                    exportLinkData(shortCode);
                }
                break;
            case 'extend':
                // Show extend dialog
                showToast('Продление доступно в боте', 'info');
                break;
            case 'delete':
                // Show delete confirmation
                if (shortCode) {
                    confirmDelete(shortCode);
                }
                break;
            case 'reason':
            case 'appeal':
                // Security actions
                showToast('Обратитесь в поддержку через бота', 'info');
                break;
            default:
                console.log('Unknown action:', action);
        }
    }

    // Attach event action click handlers (called after rendering events)
    function attachEventActionHandlers() {
        document.querySelectorAll('.event-action-btn[data-action]').forEach(btn => {
            btn.addEventListener('click', (e) => {
                e.preventDefault();
                e.stopPropagation();
                const action = btn.dataset.action;
                const code = btn.dataset.code;
                handleEventAction(action, code);
            });
        });
    }

    async function exportLinkData(shortCode) {
        try {
            // Redirect to export endpoint
            window.location.href = `/webapp/api/export/links?code=${shortCode}`;
        } catch (error) {
            showToast('Ошибка экспорта', 'error');
        }
    }

    async function confirmDelete(shortCode) {
        if (confirm(`Удалить ссылку ${shortCode}?`)) {
            try {
                await Request.delete(`/links/${shortCode}`);
                showToast('Ссылка удалена', 'success');
                loadLinks();
            } catch (error) {
                showToast('Ошибка удаления', 'error');
            }
        }
    }

    // Format relative time
    function formatRelativeTime(dateStr) {
        const date = new Date(dateStr);
        const now = new Date();
        const diffMs = now - date;
        const diffMins = Math.floor(diffMs / 60000);
        const diffHours = Math.floor(diffMs / 3600000);
        const diffDays = Math.floor(diffMs / 86400000);

        if (diffMins < 1) return 'только что';
        if (diffMins < 60) return `${diffMins} мин назад`;
        if (diffHours < 24) return `${diffHours} ч назад`;
        if (diffDays < 7) return `${diffDays} дн назад`;
        return date.toLocaleDateString('ru-RU', { day: 'numeric', month: 'short' });
    }

    async function loadTopLinks() {
        try {
            const data = await Request.get('/links?limit=5&sort=clicks');

            const container = $('#topLinks');
            if (!data.links || data.links.length === 0) {
                container.innerHTML = '<div class="empty-state"><div class="icon">📭</div>Нет ссылок</div>';
                return;
            }

            container.innerHTML = data.links.map(link => createLinkItem(link)).join('');
            attachLinkHandlers(container);
        } catch (error) {
            console.error('Failed to load top links:', error);
        }
    }

    // Links
    async function loadLinks(resetPage = true) {
        try {
            showLoading();

            if (resetPage) {
                state.currentPage = 1;
            }

            // Calculate offset from page
            state.offset = (state.currentPage - 1) * state.limit;

            // Build query params
            let params = `limit=${state.limit}&offset=${state.offset}`;
            if (state.search) {
                params += `&search=${encodeURIComponent(state.search)}`;
            }
            if (state.statusFilter) {
                params += `&status=${encodeURIComponent(state.statusFilter)}`;
            }
            if (state.sortBy) {
                params += `&sort=${encodeURIComponent(state.sortBy)}`;
            }
            if (state.tagFilter) {
                params += `&tag=${encodeURIComponent(state.tagFilter)}`;
            }

            const data = await Request.get(`/links?${params}`);

            state.total = data.total;
            state.links = data.links || [];

            renderLinks();
            updatePagination();
        } catch (error) {
            console.error('Failed to load links:', error);
        } finally {
            hideLoading();
        }
    }

    const LIST_RENDER_CAP = 50;

    function renderLinks() {
        const container = $('#linksList');

        if (state.links.length === 0) {
            container.innerHTML = '<div class="empty-state"><div class="icon">📭</div>Нет ссылок</div>';
            return;
        }

        // Render with cap for performance
        const linksToRender = state.links.slice(0, LIST_RENDER_CAP);
        state.renderedCount = linksToRender.length;

        container.innerHTML = linksToRender.map(link => createLinkItem(link)).join('');

        // Show indicator if list is capped
        if (state.links.length > LIST_RENDER_CAP) {
            container.innerHTML += `
                <div class="list-cap-indicator">
                    Показано ${LIST_RENDER_CAP} из ${state.links.length}.
                    Используйте поиск или фильтры.
                </div>
            `;
        }

        attachLinkHandlers(container);
    }

    function createLinkItem(link) {
        let statusClass = link.status;
        let statusText = link.status === 'active' ? 'Active' : link.status === 'blocked' ? 'Blocked' : 'Expired';

        if (link.is_smart && link.status === 'active') {
            statusClass = 'smart';
            statusText = 'Smart';
        }

        return `
            <div class="link-item" data-code="${link.short_code}" data-url="${link.short_url}">
                <div class="link-info">
                    <div class="link-short">${link.short_url.replace(/^https?:\/\//, '')}</div>
                    <div class="link-long">${link.long_url}</div>
                    <div class="link-meta">
                        <span class="link-clicks"><span>${formatNumber(link.raw_clicks || link.clicks)}</span> кликов</span>
                        <span class="link-status ${statusClass}">${statusText}</span>
                    </div>
                </div>
                <button class="copy-btn" data-url="${link.short_url}" title="Копировать">📋</button>
            </div>
        `;
    }

    function attachLinkHandlers(container) {
        container.querySelectorAll('.link-item').forEach(item => {
            // Main item click - open stats
            item.addEventListener('click', (e) => {
                // Don't navigate if clicking copy button
                if (e.target.closest('.copy-btn')) return;
                // Navigate via Router for deep-linking support
                Router.navigate(`/links/${item.dataset.code}`);
            });
        });

        // Copy buttons
        container.querySelectorAll('.copy-btn').forEach(btn => {
            btn.addEventListener('click', (e) => {
                e.stopPropagation();
                copyToClipboard(btn.dataset.url);
            });
        });
    }

    function updatePagination() {
        const paginationEl = $('#pagination');
        if (!paginationEl) return;

        const totalPages = Math.ceil(state.total / state.limit) || 1;

        // Hide pagination if only one page or sorting by clicks
        if (totalPages <= 1 || state.sortBy === 'clicks') {
            paginationEl.style.display = 'none';
            return;
        }

        paginationEl.style.display = 'flex';

        // Update page info
        const pageInfo = $('#pageInfo');
        if (pageInfo) {
            pageInfo.textContent = `Страница ${state.currentPage} из ${totalPages}`;
        }

        // Update button states
        const prevBtn = $('#prevPage');
        const nextBtn = $('#nextPage');

        if (prevBtn) prevBtn.disabled = state.currentPage <= 1;
        if (nextBtn) nextBtn.disabled = state.currentPage >= totalPages;
    }

    // Search
    function initSearch() {
        const input = $('#searchInput');
        let timeout;

        input.addEventListener('input', () => {
            clearTimeout(timeout);
            timeout = setTimeout(() => {
                state.search = input.value.trim();
                loadLinks();
            }, 300);
        });
    }

    // Pagination
    function initPagination() {
        const prevBtn = $('#prevPage');
        const nextBtn = $('#nextPage');

        if (prevBtn) {
            prevBtn.addEventListener('click', () => {
                if (state.currentPage > 1) {
                    state.currentPage--;
                    loadLinks(false);
                    TG.haptic.selection();
                }
            });
        }

        if (nextBtn) {
            nextBtn.addEventListener('click', () => {
                const totalPages = Math.ceil(state.total / state.limit);
                if (state.currentPage < totalPages) {
                    state.currentPage++;
                    loadLinks(false);
                    TG.haptic.selection();
                }
            });
        }
    }

    // Link stats modal
    async function openLinkStats(shortCode) {
        try {
            showLoading();
            // AAA Polish: Single request for all link data
            const data = await Request.get(`/links/${shortCode}/details`, { key: 'linkDetails' });

            state.currentLink = shortCode;
            state.currentLinkData = data; // Store for edit

            // Update MainButton for link details context
            TG.updateMainButton('linkDetails');

            // Update modal content
            $('#modalTitle').textContent = shortCode;
            $('#modalUrl').textContent = data.long_url;
            $('#modalTotalClicks').textContent = formatNumber(data.total_clicks);
            $('#modalUniqueClicks').textContent = formatNumber(data.unique_clicks);

            // Update quality score (N/A when < 20 clicks)
            const qualityEl = $('#modalQualityScore');
            if (qualityEl) {
                const score = data.quality_score;
                if (score < 0) {
                    qualityEl.textContent = 'N/A';
                    qualityEl.parentElement.className = 'stat-mini quality-na';
                } else {
                    qualityEl.textContent = score + '%';
                    qualityEl.parentElement.className = 'stat-mini quality-' +
                        (score >= 70 ? 'good' : score >= 40 ? 'warning' : 'bad');
                }
            }

            // Render charts (with error protection)
            try {
                renderClicksChart(data.clicks_by_date || []);
            } catch (e) {
                console.error('Chart render error:', e);
            }
            try {
                renderPlatformChart(data.clicks_by_platform || []);
            } catch (e) {
                console.error('Platform chart error:', e);
            }

            // Render referrers
            try {
                renderReferrers(data.clicks_by_referrer || []);
            } catch (e) {
                console.error('Referrers render error:', e);
            }

            // Sprint 3: Render geo stats
            renderGeoStats(data.clicks_by_country || []);

            // Sprint 3: Generate QR code
            const baseUrl = data.short_url ? data.short_url.split('/').slice(0, 3).join('/') : (window.location.origin || 'https://link19.ru');
            generateQR(data.short_url || `${baseUrl}/${shortCode}`);

            // Render UTM templates from combined response (no separate request)
            renderUtmTemplatesFromData(data.utm_templates || []);

            // Render campaign stats from combined response (no separate request)
            renderCampaignStatsFromData(data.campaigns);

            // Show modal
            $('#linkModal').classList.add('show');

            // Show BackButton for modal
            TG.showBackButton();
        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to load link stats:', error);
                showError('Не удалось загрузить статистику');
                // Navigate back on error
                Router.navigate('/links');
            }
        } finally {
            hideLoading();
        }
    }

    function renderClicksChart(data) {
        const ctx = $('#clicksChart').getContext('2d');

        // Destroy existing chart
        if (state.charts.clicks) {
            state.charts.clicks.destroy();
        }

        if (data.length === 0) {
            ctx.canvas.parentElement.style.display = 'none';
            return;
        }

        ctx.canvas.parentElement.style.display = 'block';

        // Sort by date and take last 14 days
        const sortedData = [...data].sort((a, b) => new Date(a.date) - new Date(b.date)).slice(-14);

        state.charts.clicks = new Chart(ctx, {
            type: 'line',
            data: {
                labels: sortedData.map(d => formatDate(d.date)),
                datasets: [{
                    label: 'Клики',
                    data: sortedData.map(d => d.count),
                    borderColor: '#f59e0b',
                    backgroundColor: 'rgba(245, 158, 11, 0.1)',
                    fill: true,
                    tension: 0.4
                }]
            },
            options: {
                responsive: true,
                maintainAspectRatio: false,
                plugins: {
                    legend: { display: false }
                },
                scales: {
                    x: {
                        ticks: { color: '#a0a0a0' },
                        grid: { color: 'rgba(255,255,255,0.05)' }
                    },
                    y: {
                        beginAtZero: true,
                        ticks: { color: '#a0a0a0' },
                        grid: { color: 'rgba(255,255,255,0.05)' }
                    }
                }
            }
        });
    }

    function renderPlatformChart(data) {
        const ctx = $('#platformChart').getContext('2d');

        // Destroy existing chart
        if (state.charts.platform) {
            state.charts.platform.destroy();
        }

        if (data.length === 0) {
            ctx.canvas.parentElement.style.display = 'none';
            return;
        }

        ctx.canvas.parentElement.style.display = 'block';

        const colors = [
            '#f59e0b', '#22c55e', '#3b82f6', '#a855f7', '#ef4444', '#6b7280'
        ];

        state.charts.platform = new Chart(ctx, {
            type: 'doughnut',
            data: {
                labels: data.map(d => d.platform),
                datasets: [{
                    data: data.map(d => d.count),
                    backgroundColor: colors.slice(0, data.length),
                    borderWidth: 0
                }]
            },
            options: {
                responsive: true,
                maintainAspectRatio: false,
                plugins: {
                    legend: {
                        position: 'bottom',
                        labels: { color: '#a0a0a0' }
                    }
                }
            }
        });
    }

    function renderReferrers(data) {
        const container = $('#referrerList');

        if (data.length === 0) {
            container.innerHTML = '<div style="color: var(--text-secondary); text-align: center; padding: 12px;">Нет данных</div>';
            return;
        }

        container.innerHTML = data.map(r => `
            <div class="referrer-item">
                <span class="referrer-name">${r.referrer}</span>
                <span class="referrer-count">${formatNumber(r.count)}</span>
            </div>
        `).join('');
    }

    // UTM Templates for modal generator
    async function loadUtmTemplatesForModal() {
        const select = $('#utmTemplateSelect');
        const generatedDiv = $('#generatedUtmUrl');
        if (!select) return;

        // Reset state
        select.innerHTML = '<option value="">Выберите шаблон...</option>';
        if (generatedDiv) generatedDiv.style.display = 'none';

        try {
            const data = await Request.get('/templates');
            const templates = data.templates || [];

            // Add system templates first
            const systemTemplates = [
                { name: 'Telegram Post', utm_source: 'telegram', utm_medium: 'social', utm_campaign: 'post' },
                { name: 'Telegram Bio', utm_source: 'telegram', utm_medium: 'bio', utm_campaign: 'profile' },
                { name: 'Instagram Story', utm_source: 'instagram', utm_medium: 'story', utm_campaign: 'story' },
                { name: 'Instagram Bio', utm_source: 'instagram', utm_medium: 'bio', utm_campaign: 'profile' },
                { name: 'TikTok Bio', utm_source: 'tiktok', utm_medium: 'bio', utm_campaign: 'profile' },
                { name: 'YouTube Description', utm_source: 'youtube', utm_medium: 'description', utm_campaign: 'video' },
                { name: 'Email Newsletter', utm_source: 'email', utm_medium: 'newsletter', utm_campaign: 'campaign' },
                { name: 'QR Code', utm_source: 'qr', utm_medium: 'offline', utm_campaign: 'print' }
            ];

            // Add system templates
            systemTemplates.forEach(t => {
                const option = document.createElement('option');
                option.value = JSON.stringify(t);
                option.textContent = '📌 ' + t.name;
                select.appendChild(option);
            });

            // Add user templates if any
            if (templates.length > 0) {
                templates.forEach(t => {
                    const option = document.createElement('option');
                    option.value = JSON.stringify(t);
                    option.textContent = '⭐ ' + t.name;
                    select.appendChild(option);
                });
            }
        } catch (e) {
            console.error('Failed to load templates:', e);
        }
    }

    // Generate tracking URL from template
    function generateTrackingUrl(shortCode, template) {
        const baseUrl = window.location.origin || 'https://link19.ru';
        const url = new URL(`${baseUrl}/${shortCode}`);

        if (template.utm_source) url.searchParams.set('utm_source', template.utm_source);
        if (template.utm_medium) url.searchParams.set('utm_medium', template.utm_medium);
        if (template.utm_campaign) url.searchParams.set('utm_campaign', template.utm_campaign);
        if (template.utm_content) url.searchParams.set('utm_content', template.utm_content);
        if (template.utm_term) url.searchParams.set('utm_term', template.utm_term);

        return url.toString();
    }

    // Load campaign stats for link modal
    async function loadLinkCampaignStats(shortCode) {
        const section = $('#campaignStatsSection');
        if (!section) return;

        try {
            const stats = await Request.get(`/links/${shortCode}/campaigns`);

            if (stats.total_clicks > 0) {
                section.style.display = 'block';
                $('#modalCampaignClicks').textContent = formatNumber(stats.total_clicks);
                renderCompactBreakdown('#modalByCampaign', stats.by_campaign || []);
                renderCompactBreakdown('#modalBySource', stats.by_source || []);
            } else {
                section.style.display = 'none';
            }
        } catch (e) {
            console.error('Failed to load campaign stats:', e);
            section.style.display = 'none';
        }
    }

    // Render compact breakdown list
    function renderCompactBreakdown(selector, data) {
        const el = $(selector);
        if (!el) return;

        if (!data || data.length === 0) {
            el.innerHTML = '<div class="no-data">Нет данных</div>';
            return;
        }

        el.innerHTML = data.slice(0, 5).map(item => `
            <div class="breakdown-item compact">
                <span class="breakdown-name">${item.name || '(пусто)'}</span>
                <span class="breakdown-count">${formatNumber(item.count)}</span>
            </div>
        `).join('');
    }

    // AAA Polish: Render UTM templates from combined response (no separate request)
    function renderUtmTemplatesFromData(templates) {
        const select = $('#utmTemplateSelect');
        const generatedDiv = $('#generatedUtmUrl');
        if (!select) return;

        // Reset state
        select.innerHTML = '<option value="">Выберите шаблон...</option>';
        if (generatedDiv) generatedDiv.style.display = 'none';

        if (!templates || templates.length === 0) return;

        // Separate system and user templates
        templates.forEach(t => {
            const option = document.createElement('option');
            option.value = JSON.stringify(t);
            // System templates have is_system flag or id starting with 'sys-'
            const isSystem = t.is_system || (t.id && t.id.startsWith('sys-'));
            option.textContent = (isSystem ? '📌 ' : '⭐ ') + t.name;
            select.appendChild(option);
        });
    }

    // AAA Polish: Render campaign stats from combined response (no separate request)
    function renderCampaignStatsFromData(campaigns) {
        const section = $('#campaignStatsSection');
        if (!section) return;

        if (campaigns && campaigns.total_clicks > 0) {
            section.style.display = 'block';
            $('#modalCampaignClicks').textContent = formatNumber(campaigns.total_clicks);
            renderCompactBreakdown('#modalByCampaign', campaigns.by_campaign || []);
            renderCompactBreakdown('#modalBySource', campaigns.by_source || []);
        } else {
            section.style.display = 'none';
        }
    }

    // Modal handlers
    function initModal() {
        $('#closeModal').addEventListener('click', closeModal);

        $('#linkModal').addEventListener('click', (e) => {
            if (e.target === $('#linkModal')) {
                closeModal();
            }
        });

        // Escape key to close modal
        document.addEventListener('keydown', (e) => {
            if (e.key === 'Escape' && state.currentLink) {
                closeModal();
            }
        });

        $('#deleteLink').addEventListener('click', async () => {
            if (!state.currentLink) return;

            const confirmed = await TG.showConfirm('Удалить эту ссылку?');

            if (confirmed) {
                await deleteLink(state.currentLink);
            }
        });

        // Edit button
        const editBtn = $('#editLink');
        if (editBtn) {
            editBtn.addEventListener('click', () => {
                if (!state.currentLink || !state.currentLinkData) return;
                openEditModal(
                    state.currentLink,
                    state.currentLinkData.long_url,
                    state.currentLinkData.smart_link_config
                );
            });
        }

        // UTM Generator: Generate button
        const generateBtn = $('#generateUtmBtn');
        if (generateBtn) {
            generateBtn.addEventListener('click', () => {
                const select = $('#utmTemplateSelect');
                const generatedDiv = $('#generatedUtmUrl');
                const urlInput = $('#utmUrlInput');

                if (!select.value || !state.currentLink) {
                    UI.toast('Выберите шаблон', { type: 'error' });
                    return;
                }

                try {
                    const template = JSON.parse(select.value);
                    const url = generateTrackingUrl(state.currentLink, template);
                    urlInput.value = url;
                    generatedDiv.style.display = 'flex';
                    TG.haptic.impact('light');
                } catch (e) {
                    console.error('Failed to generate URL:', e);
                    UI.toast('Ошибка генерации', { type: 'error' });
                }
            });
        }

        // UTM Generator: Copy button
        const copyUtmBtn = $('#copyUtmUrl');
        if (copyUtmBtn) {
            copyUtmBtn.addEventListener('click', async () => {
                const urlInput = $('#utmUrlInput');
                if (!urlInput.value) return;

                try {
                    await navigator.clipboard.writeText(urlInput.value);
                    UI.toast('Скопировано!', { type: 'success' });
                    TG.haptic.notification('success');
                } catch (e) {
                    // Fallback for older browsers
                    urlInput.select();
                    document.execCommand('copy');
                    UI.toast('Скопировано!', { type: 'success' });
                }
            });
        }
    }

    // Premium modal initialization
    function initPremiumModal() {
        const modal = $('#premiumModal');
        const closeBtn = $('#closePremiumModal');

        if (closeBtn) {
            closeBtn.addEventListener('click', hidePremiumModal);
        }

        // Close on backdrop click
        if (modal) {
            modal.addEventListener('click', (e) => {
                if (e.target === modal) hidePremiumModal();
            });
        }

        // Plan buttons
        const planButtons = document.querySelectorAll('.premium-plan');
        planButtons.forEach(btn => {
            btn.addEventListener('click', () => {
                const plan = btn.dataset.plan;
                buyPremium(plan);
            });
        });
    }

    function closeModal() {
        $('#linkModal').classList.remove('show');
        state.currentLink = null;

        // Update MainButton back to links context
        TG.updateMainButton('links');

        // Navigate back to links
        if (location.hash.includes('/links/')) {
            Router.navigate('/links');
        }
    }

    // Optimistic delete with undo
    async function deleteLink(shortCode) {
        // 1. Optimistically remove from UI
        const deletedLink = state.links.find(l => l.short_code === shortCode);
        const deletedIndex = state.links.findIndex(l => l.short_code === shortCode);

        if (!deletedLink) return;

        state.links = state.links.filter(l => l.short_code !== shortCode);
        renderLinks();
        closeModal();

        // Cancel any pending delete
        if (state.pendingDelete) {
            state.pendingDelete.abort();
        }

        // 2. Show undo toast
        UI.toast('Ссылка удалена', {
            type: 'success',
            duration: 10000,
            action: {
                label: 'Отменить',
                handler: () => {
                    // Restore optimistically
                    state.links.splice(deletedIndex, 0, deletedLink);
                    renderLinks();
                    // Cancel pending delete
                    if (state.pendingDelete) {
                        state.pendingDelete.abort();
                        state.pendingDelete = null;
                    }
                    UI.toast('Восстановлено', { type: 'info', duration: 2000 });
                }
            }
        });

        // 3. Delay actual API call to allow undo
        state.pendingDelete = new AbortController();

        try {
            await sleep(2000); // 2 second delay for undo window

            if (state.pendingDelete?.signal.aborted) return;

            await Request.delete(`/links/${shortCode}`, {
                signal: state.pendingDelete.signal
            });

            TG.haptic.notification('success');
            state.pendingDelete = null;
        } catch (err) {
            if (err.name === 'AbortError') return;

            // Revert on failure
            state.links.splice(deletedIndex, 0, deletedLink);
            renderLinks();
            UI.toast('Не удалось удалить', { type: 'error' });
            state.pendingDelete = null;
        }
    }

    async function restoreLink(shortCode) {
        try {
            showLoading();
            await Request.post(`/links/${shortCode}/restore`);

            // Reload links to get restored link
            await loadLinks();

            UI.toast('Ссылка восстановлена', { type: 'success' });
        } catch (error) {
            console.error('Failed to restore link:', error);
            showError('Не удалось восстановить ссылку');
        } finally {
            hideLoading();
        }
    }

    // User info
    function updateUserInfo() {
        if (TG.tg?.initDataUnsafe?.user) {
            const user = TG.tg.initDataUnsafe.user;
            const name = user.first_name || user.username || 'User';
            $('#userInfo').textContent = `@${user.username || name}`;
        }
    }

    // Period switcher
    function initPeriodSwitcher() {
        const container = $('#periodSwitcher');
        if (!container) return;

        // First remove all active classes (important for restored state)
        container.querySelectorAll('.period-btn').forEach(b => b.classList.remove('active'));

        // Update UI to match state
        container.querySelectorAll('.period-btn').forEach(btn => {
            if (btn.dataset.period === state.period) {
                btn.classList.add('active');
            }
            btn.addEventListener('click', () => {
                container.querySelectorAll('.period-btn').forEach(b => b.classList.remove('active'));
                btn.classList.add('active');
                state.period = btn.dataset.period;
                saveFilters();
                loadOverview();
            });
        });
    }

    // Tags
    async function loadTags() {
        try {
            const data = await Request.get('/tags');
            state.tags = data.tags || [];
            renderTagChips();
        } catch (error) {
            console.error('Failed to load tags:', error);
        }
    }

    function renderTagChips() {
        const container = $('#tagChips');
        if (!container) return;

        let html = '<span class="tag-chip' + (state.tagFilter === '' ? ' active' : '') + '" data-tag="">Все</span>';
        state.tags.forEach(tag => {
            const active = state.tagFilter === tag.tag ? ' active' : '';
            html += `<span class="tag-chip${active}" data-tag="${tag.tag}">#${tag.tag} (${tag.count})</span>`;
        });

        container.innerHTML = html;

        // Attach handlers
        container.querySelectorAll('.tag-chip').forEach(chip => {
            chip.addEventListener('click', () => {
                const tag = chip.dataset.tag;
                if (state.tagFilter === tag) return;

                container.querySelectorAll('.tag-chip').forEach(c => c.classList.remove('active'));
                chip.classList.add('active');
                state.tagFilter = tag;
                saveFilters();
                loadLinks();
            });
        });
    }

    // Export
    function initExport() {
        const btn = $('#exportBtn');
        if (!btn) return;

        btn.addEventListener('click', async () => {
            try {
                showLoading();
                let url = '/webapp/api/export/links';
                if (state.tagFilter) {
                    url += `?tag=${encodeURIComponent(state.tagFilter)}`;
                }

                // Fetch as blob
                const response = await fetch(url, {
                    headers: { 'X-Telegram-Init-Data': getInitData() }
                });

                if (!response.ok) throw new Error('Export failed');

                const blob = await response.blob();
                const downloadUrl = window.URL.createObjectURL(blob);
                const a = document.createElement('a');
                a.href = downloadUrl;
                a.download = `link19-links-${new Date().toISOString().split('T')[0]}.csv`;
                document.body.appendChild(a);
                a.click();
                document.body.removeChild(a);
                window.URL.revokeObjectURL(downloadUrl);

                if (tg) tg.showAlert('Экспорт завершён');
            } catch (error) {
                console.error('Export failed:', error);
                showError('Не удалось экспортировать');
            } finally {
                hideLoading();
            }
        });
    }

    // Mark events as read
    async function markEventsRead() {
        try {
            await Request.post('/events/read');
            state.unreadEvents = 0;
            updateEventsBadge();
        } catch (error) {
            console.error('Failed to mark events read:', error);
        }
    }

    // Settings
    async function loadSettings() {
        try {
            showLoading();
            const data = await Request.get('/settings');
            state.settings = data;
            renderSettings();
        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to load settings:', error);
            }
        } finally {
            hideLoading();
        }
    }

    function renderSettings() {
        const container = $('#settingsContent');
        if (!container || !state.settings) return;

        const s = state.settings;
        const isPaid = s.subscription !== 'free';

        // Map subscription types to display names (Russian)
        const subNames = {
            'free': 'Бесплатный',
            'monthly': 'Месячный',
            'yearly': 'Годовой',
            'lifetime': 'Навсегда'
        };
        const subName = subNames[s.subscription] || s.subscription;

        // Calculate days left
        let daysLeftText = '';
        let expiringClass = '';
        if (s.expires_at && isPaid && s.subscription !== 'lifetime') {
            const expires = new Date(s.expires_at);
            const now = new Date();
            const daysLeft = Math.ceil((expires - now) / (1000 * 60 * 60 * 24));
            if (daysLeft <= 7 && daysLeft > 0) {
                expiringClass = 'expiring';
                daysLeftText = ` (${daysLeft} ${pluralize(daysLeft, 'день', 'дня', 'дней')})`;
            } else if (daysLeft <= 0) {
                expiringClass = 'expired';
            }
        }

        // Usage data from API
        const usage = s.usage || { links_used: 0, links_limit: 25, usage_percent: 0 };
        const limits = s.limits || {};
        const usagePercent = Math.min(usage.usage_percent, 100);
        const usageBarClass = usagePercent >= 90 ? 'critical' : usagePercent >= 80 ? 'warning' : '';

        container.innerHTML = `
            <div class="settings-section">
                <h3>Использование ссылок</h3>
                <div class="settings-card">
                    <div class="usage-bar-container">
                        <div class="usage-bar ${usageBarClass}" style="width: ${usagePercent}%"></div>
                    </div>
                    <div class="usage-info">
                        <span>${usage.links_used} из ${usage.links_limit}</span>
                        <span class="usage-percent">${Math.round(usagePercent)}%</span>
                    </div>
                    ${limits.ttl_days > 0
                        ? `<p class="ttl-note">Ссылки истекают через ${limits.ttl_days} ${pluralize(limits.ttl_days, 'день', 'дня', 'дней')}</p>`
                        : `<p class="ttl-note">Ваши ссылки не истекают</p>`
                    }
                </div>
            </div>

            <div class="settings-section">
                <h3>Подписка</h3>
                <div class="settings-card">
                    <div class="settings-row">
                        <span>Тариф</span>
                        <span class="settings-value ${isPaid ? 'premium' : ''} ${expiringClass}">${subName}${daysLeftText}</span>
                    </div>
                    ${s.expires_at && isPaid && s.subscription !== 'lifetime' ? `
                    <div class="settings-row">
                        <span>Активна до</span>
                        <span class="settings-value ${expiringClass}">${new Date(s.expires_at).toLocaleDateString('ru-RU')}</span>
                    </div>
                    ` : ''}
                </div>
            </div>

            <div class="settings-section">
                <h3>Возможности плана</h3>
                <div class="settings-card">
                    <ul class="plan-features">
                        <li class="feature">${limits.links || 25} ссылок</li>
                        <li class="feature ${limits.smart_links ? '' : 'disabled'}">${limits.smart_links || 'Нет'} Smart Links</li>
                        <li class="feature ${limits.geo_targeting ? '' : 'disabled'}">Гео-таргетинг</li>
                        <li class="feature disabled">Кастомные коды <span class="dev-badge">в разработке</span></li>
                        <li class="feature ${!limits.interstitial ? '' : 'disabled'}">Прямой редирект</li>
                    </ul>
                </div>
            </div>

            <div class="settings-section">
                <a href="https://t.me/link19_bot" class="btn btn-primary">Открыть бота</a>
            </div>

            <div class="settings-section" id="notificationSettingsSection">
                <h3>Уведомления в Telegram</h3>
                <div class="settings-card">
                    <div class="notification-loading">Загрузка...</div>
                </div>
            </div>
        `;

        // Load notification settings after rendering main settings
        loadNotificationSettings();
    }

    // Notification Settings
    let notificationSettings = null;
    let notificationTags = [];

    async function loadNotificationSettings() {
        const section = $('#notificationSettingsSection');
        if (!section) return;

        try {
            const data = await Request.get('/settings/notifications');
            notificationSettings = data.settings || {
                enabled: true,
                events: {
                    spike: true,
                    milestone: true,
                    security: true,
                    expiring: true,
                    first_click: false,
                    geo_new: false,
                    ref_new: false
                },
                tag_filter: null
            };
            notificationTags = data.tags || [];
            renderNotificationSettings();
        } catch (error) {
            console.error('Failed to load notification settings:', error);
            section.querySelector('.settings-card').innerHTML = '<p class="error-text">Ошибка загрузки</p>';
        }
    }

    function renderNotificationSettings() {
        const section = $('#notificationSettingsSection');
        if (!section || !notificationSettings) return;

        const s = notificationSettings;
        const disabledClass = !s.enabled ? 'disabled-section' : '';

        section.querySelector('.settings-card').innerHTML = `
            <div class="settings-row toggle-row">
                <span>Уведомления включены</span>
                <label class="toggle">
                    <input type="checkbox" id="notifyEnabled" ${s.enabled ? 'checked' : ''}>
                    <span class="slider"></span>
                </label>
            </div>

            <div class="notification-events ${disabledClass}">
                <div class="settings-row toggle-row">
                    <span>🚀 Всплеск трафика</span>
                    <label class="toggle small">
                        <input type="checkbox" id="notifySpike" ${s.events?.spike ? 'checked' : ''} ${!s.enabled ? 'disabled' : ''}>
                        <span class="slider"></span>
                    </label>
                </div>
                <div class="settings-row toggle-row">
                    <span>🎯 Milestones</span>
                    <label class="toggle small">
                        <input type="checkbox" id="notifyMilestone" ${s.events?.milestone ? 'checked' : ''} ${!s.enabled ? 'disabled' : ''}>
                        <span class="slider"></span>
                    </label>
                </div>
                <div class="settings-row toggle-row">
                    <span>🛡️ Безопасность</span>
                    <label class="toggle small">
                        <input type="checkbox" id="notifySecurity" ${s.events?.security ? 'checked' : ''} ${!s.enabled ? 'disabled' : ''}>
                        <span class="slider"></span>
                    </label>
                </div>
                <div class="settings-row toggle-row">
                    <span>⏰ Истекающие ссылки</span>
                    <label class="toggle small">
                        <input type="checkbox" id="notifyExpiring" ${s.events?.expiring ? 'checked' : ''} ${!s.enabled ? 'disabled' : ''}>
                        <span class="slider"></span>
                    </label>
                </div>
                <div class="settings-row toggle-row">
                    <span>🎉 Первый клик</span>
                    <label class="toggle small">
                        <input type="checkbox" id="notifyFirstClick" ${s.events?.first_click ? 'checked' : ''} ${!s.enabled ? 'disabled' : ''}>
                        <span class="slider"></span>
                    </label>
                </div>
                <div class="settings-row toggle-row">
                    <span>🌍 Новая география</span>
                    <label class="toggle small">
                        <input type="checkbox" id="notifyGeoNew" ${s.events?.geo_new ? 'checked' : ''} ${!s.enabled ? 'disabled' : ''}>
                        <span class="slider"></span>
                    </label>
                </div>
                <div class="settings-row toggle-row">
                    <span>🔗 Новый источник</span>
                    <label class="toggle small">
                        <input type="checkbox" id="notifyRefNew" ${s.events?.ref_new ? 'checked' : ''} ${!s.enabled ? 'disabled' : ''}>
                        <span class="slider"></span>
                    </label>
                </div>
            </div>

            ${notificationTags.length > 0 ? `
            <div class="settings-row ${disabledClass}">
                <span>Только для тега</span>
                <select id="tagFilter" class="tag-filter-select" ${!s.enabled ? 'disabled' : ''}>
                    <option value="">Все ссылки</option>
                    ${notificationTags.map(t => `<option value="${t.tag}" ${s.tag_filter === t.tag ? 'selected' : ''}>${t.tag}</option>`).join('')}
                </select>
            </div>
            ` : ''}
        `;

        // Attach event listeners
        attachNotificationListeners();
    }

    function attachNotificationListeners() {
        const enabledToggle = $('#notifyEnabled');
        if (enabledToggle) {
            enabledToggle.addEventListener('change', (e) => {
                notificationSettings.enabled = e.target.checked;
                renderNotificationSettings();
                saveNotificationSettings();
            });
        }

        // Event toggles
        const eventMappings = {
            'notifySpike': 'spike',
            'notifyMilestone': 'milestone',
            'notifySecurity': 'security',
            'notifyExpiring': 'expiring',
            'notifyFirstClick': 'first_click',
            'notifyGeoNew': 'geo_new',
            'notifyRefNew': 'ref_new'
        };

        Object.entries(eventMappings).forEach(([id, eventKey]) => {
            const checkbox = $(`#${id}`);
            if (checkbox) {
                checkbox.addEventListener('change', (e) => {
                    if (!notificationSettings.events) {
                        notificationSettings.events = {};
                    }
                    notificationSettings.events[eventKey] = e.target.checked;
                    saveNotificationSettings();
                });
            }
        });

        // Tag filter
        const tagFilter = $('#tagFilter');
        if (tagFilter) {
            tagFilter.addEventListener('change', (e) => {
                notificationSettings.tag_filter = e.target.value || null;
                saveNotificationSettings();
            });
        }
    }

    async function saveNotificationSettings() {
        try {
            await Request.put('/settings/notifications', notificationSettings);
        } catch (error) {
            console.error('Failed to save notification settings:', error);
            showToast('Ошибка сохранения настроек', 'error');
        }
    }

    // ========================================
    // CREATE/EDIT LINK (Sprint 3)
    // ========================================

    // Country data for geo-targeting (ISO 3166-1 alpha-2)
    const COUNTRIES = [
        { code: 'RU', name: 'Россия', flag: '🇷🇺' },
        { code: 'US', name: 'США', flag: '🇺🇸' },
        { code: 'UA', name: 'Украина', flag: '🇺🇦' },
        { code: 'BY', name: 'Беларусь', flag: '🇧🇾' },
        { code: 'KZ', name: 'Казахстан', flag: '🇰🇿' },
        { code: 'DE', name: 'Германия', flag: '🇩🇪' },
        { code: 'GB', name: 'Великобритания', flag: '🇬🇧' },
        { code: 'FR', name: 'Франция', flag: '🇫🇷' },
        { code: 'IT', name: 'Италия', flag: '🇮🇹' },
        { code: 'ES', name: 'Испания', flag: '🇪🇸' },
        { code: 'PL', name: 'Польша', flag: '🇵🇱' },
        { code: 'NL', name: 'Нидерланды', flag: '🇳🇱' },
        { code: 'PT', name: 'Португалия', flag: '🇵🇹' },
        { code: 'CZ', name: 'Чехия', flag: '🇨🇿' },
        { code: 'AT', name: 'Австрия', flag: '🇦🇹' },
        { code: 'CH', name: 'Швейцария', flag: '🇨🇭' },
        { code: 'BE', name: 'Бельгия', flag: '🇧🇪' },
        { code: 'SE', name: 'Швеция', flag: '🇸🇪' },
        { code: 'NO', name: 'Норвегия', flag: '🇳🇴' },
        { code: 'FI', name: 'Финляндия', flag: '🇫🇮' },
        { code: 'DK', name: 'Дания', flag: '🇩🇰' },
        { code: 'CA', name: 'Канада', flag: '🇨🇦' },
        { code: 'AU', name: 'Австралия', flag: '🇦🇺' },
        { code: 'NZ', name: 'Новая Зеландия', flag: '🇳🇿' },
        { code: 'BR', name: 'Бразилия', flag: '🇧🇷' },
        { code: 'MX', name: 'Мексика', flag: '🇲🇽' },
        { code: 'AR', name: 'Аргентина', flag: '🇦🇷' },
        { code: 'IN', name: 'Индия', flag: '🇮🇳' },
        { code: 'CN', name: 'Китай', flag: '🇨🇳' },
        { code: 'JP', name: 'Япония', flag: '🇯🇵' },
        { code: 'KR', name: 'Южная Корея', flag: '🇰🇷' },
        { code: 'TR', name: 'Турция', flag: '🇹🇷' },
        { code: 'IL', name: 'Израиль', flag: '🇮🇱' },
        { code: 'AE', name: 'ОАЭ', flag: '🇦🇪' },
        { code: 'SA', name: 'Саудовская Аравия', flag: '🇸🇦' },
        { code: 'EG', name: 'Египет', flag: '🇪🇬' },
        { code: 'ZA', name: 'ЮАР', flag: '🇿🇦' },
        { code: 'SG', name: 'Сингапур', flag: '🇸🇬' },
        { code: 'MY', name: 'Малайзия', flag: '🇲🇾' },
        { code: 'TH', name: 'Таиланд', flag: '🇹🇭' },
        { code: 'VN', name: 'Вьетнам', flag: '🇻🇳' },
        { code: 'ID', name: 'Индонезия', flag: '🇮🇩' },
        { code: 'PH', name: 'Филиппины', flag: '🇵🇭' },
        { code: 'UZ', name: 'Узбекистан', flag: '🇺🇿' },
        { code: 'AZ', name: 'Азербайджан', flag: '🇦🇿' },
        { code: 'GE', name: 'Грузия', flag: '🇬🇪' },
        { code: 'AM', name: 'Армения', flag: '🇦🇲' },
        { code: 'MD', name: 'Молдова', flag: '🇲🇩' },
        { code: 'LT', name: 'Литва', flag: '🇱🇹' },
        { code: 'LV', name: 'Латвия', flag: '🇱🇻' },
        { code: 'EE', name: 'Эстония', flag: '🇪🇪' }
    ];

    // Country flags mapping for display
    const countryFlags = {};
    COUNTRIES.forEach(c => { countryFlags[c.code] = c.flag; });
    countryFlags['Unknown'] = '🌍';

    function getCountryFlag(code) {
        return countryFlags[code] || '🌍';
    }

    function getCountryName(code) {
        const country = COUNTRIES.find(c => c.code === code);
        return country ? country.name : code;
    }

    // Geo-targeting state for create/edit modals
    let createGeoTargets = {}; // { "RU": "https://...", "US": "https://..." }
    let editGeoTargets = {};

    // Render geo-targets list for create modal
    function renderCreateGeoTargets() {
        const container = $('#createGeoList');
        if (!container) return;

        const entries = Object.entries(createGeoTargets);
        if (entries.length === 0) {
            container.innerHTML = '<div class="geo-empty">Нет гео-таргетов</div>';
            return;
        }

        container.innerHTML = entries.map(([code, url]) => `
            <div class="geo-item" data-code="${code}">
                <span class="geo-flag">${getCountryFlag(code)}</span>
                <span class="geo-code">${code}</span>
                <input type="url" class="geo-url-input" value="${url}" placeholder="https://" data-code="${code}">
                <button type="button" class="geo-remove" data-code="${code}">✕</button>
            </div>
        `).join('');

        // Attach handlers
        container.querySelectorAll('.geo-url-input').forEach(input => {
            input.addEventListener('change', (e) => {
                createGeoTargets[e.target.dataset.code] = e.target.value.trim();
            });
        });
        container.querySelectorAll('.geo-remove').forEach(btn => {
            btn.addEventListener('click', (e) => {
                delete createGeoTargets[e.target.dataset.code];
                renderCreateGeoTargets();
            });
        });
    }

    // Render geo-targets list for edit modal
    function renderEditGeoTargets() {
        const container = $('#editGeoList');
        if (!container) return;

        const entries = Object.entries(editGeoTargets);
        if (entries.length === 0) {
            container.innerHTML = '<div class="geo-empty">Нет гео-таргетов</div>';
            return;
        }

        container.innerHTML = entries.map(([code, url]) => `
            <div class="geo-item" data-code="${code}">
                <span class="geo-flag">${getCountryFlag(code)}</span>
                <span class="geo-code">${code}</span>
                <input type="url" class="geo-url-input" value="${url}" placeholder="https://" data-code="${code}">
                <button type="button" class="geo-remove" data-code="${code}">✕</button>
            </div>
        `).join('');

        // Attach handlers
        container.querySelectorAll('.geo-url-input').forEach(input => {
            input.addEventListener('change', (e) => {
                editGeoTargets[e.target.dataset.code] = e.target.value.trim();
            });
        });
        container.querySelectorAll('.geo-remove').forEach(btn => {
            btn.addEventListener('click', (e) => {
                delete editGeoTargets[e.target.dataset.code];
                renderEditGeoTargets();
            });
        });
    }

    // Populate country select options
    function populateCountrySelect(selectId, excludeCodes = []) {
        const select = $(selectId);
        if (!select) return;

        select.innerHTML = '<option value="">Выберите страну...</option>';
        COUNTRIES.forEach(country => {
            if (!excludeCodes.includes(country.code)) {
                select.innerHTML += `<option value="${country.code}">${country.flag} ${country.name} (${country.code})</option>`;
            }
        });
    }

    // Add geo-target from select
    function addGeoTargetFromSelect(selectId, targets, renderFn) {
        const select = $(selectId);
        if (!select || !select.value) return;

        const code = select.value;
        if (!targets[code]) {
            targets[code] = '';
            renderFn();
        }
        select.value = '';
        // Re-populate to exclude already added
        populateCountrySelect(selectId, Object.keys(targets));
    }

    // Create Link Modal
    function openCreateModal() {
        const modal = $('#createModal');
        if (!modal) return;

        // Reset form
        $('#createLongUrl').value = '';
        $('#createIosUrl').value = '';
        $('#createAndroidUrl').value = '';

        // Reset geo-targets
        createGeoTargets = {};
        renderCreateGeoTargets();
        populateCountrySelect('#createGeoSelect', []);

        // Close smart link and geo sections
        const smartDetails = modal.querySelector('.smart-link-section');
        const geoDetails = modal.querySelector('.geo-section');
        if (smartDetails) smartDetails.removeAttribute('open');
        if (geoDetails) geoDetails.removeAttribute('open');

        modal.classList.add('show');
        TG.showBackButton();
        TG.updateMainButton('create');
    }

    function closeCreateModal() {
        const modal = $('#createModal');
        if (modal) modal.classList.remove('show');
        Router.navigate('/links');
    }

    async function handleCreateLink(e) {
        e.preventDefault();

        const longUrl = $('#createLongUrl').value.trim();
        if (!longUrl) {
            UI.toast('Введите URL', { type: 'error' });
            return;
        }

        // Smart Link config
        const iosUrl = $('#createIosUrl').value.trim();
        const androidUrl = $('#createAndroidUrl').value.trim();

        // Get geo-targets (filter out empty URLs)
        const geoTargets = {};
        Object.entries(createGeoTargets).forEach(([code, url]) => {
            if (url && url.trim()) {
                geoTargets[code] = url.trim();
            }
        });
        const hasGeoTargets = Object.keys(geoTargets).length > 0;

        let smartLinkConfig = null;
        if (iosUrl || androidUrl || hasGeoTargets) {
            smartLinkConfig = {
                ios_url: iosUrl || undefined,
                android_url: androidUrl || undefined,
                default_url: longUrl,
                geo_targets: hasGeoTargets ? geoTargets : undefined
            };
        }

        try {
            showLoading();
            const data = await Request.post('/links', {
                long_url: longUrl,
                smart_link_config: smartLinkConfig
            });

            TG.haptic.notification('success');
            UI.toast('Ссылка создана!', { type: 'success' });

            // Reload links and navigate
            await loadLinks();
            closeCreateModal();

            // Navigate to the new link stats
            Router.navigate(`/links/${data.short_code}`);

        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to create link:', error);
                handleAPIError(error, 'Не удалось создать ссылку');
            }
        } finally {
            hideLoading();
        }
    }

    function initCreateModal() {
        const modal = $('#createModal');
        if (!modal) return;

        // Close button
        modal.querySelector('.close-btn')?.addEventListener('click', closeCreateModal);

        // Close on backdrop click
        modal.addEventListener('click', (e) => {
            if (e.target === modal) closeCreateModal();
        });

        // Form submit
        const form = $('#createLinkForm');
        if (form) {
            form.addEventListener('submit', handleCreateLink);
        }

        // Geo-targeting: add country button
        const addGeoBtn = $('#addCreateGeo');
        if (addGeoBtn) {
            addGeoBtn.addEventListener('click', () => {
                addGeoTargetFromSelect('#createGeoSelect', createGeoTargets, renderCreateGeoTargets);
            });
        }

        // Initialize country select
        populateCountrySelect('#createGeoSelect', []);
    }

    // Edit Link
    function openEditModal(shortCode, currentUrl, smartConfig) {
        state.editingLink = shortCode;

        const modal = $('#editModal');
        if (!modal) return;

        $('#editLongUrl').value = currentUrl;
        $('#editIosUrl').value = smartConfig?.ios_url || '';
        $('#editAndroidUrl').value = smartConfig?.android_url || '';

        // Load existing geo-targets
        editGeoTargets = smartConfig?.geo_targets ? { ...smartConfig.geo_targets } : {};
        renderEditGeoTargets();
        populateCountrySelect('#editGeoSelect', Object.keys(editGeoTargets));

        modal.classList.add('show');
    }

    function closeEditModal() {
        const modal = $('#editModal');
        if (modal) modal.classList.remove('show');
        state.editingLink = null;
    }

    async function handleUpdateLink(e) {
        e.preventDefault();

        if (!state.editingLink) return;

        const longUrl = $('#editLongUrl').value.trim();
        const iosUrl = $('#editIosUrl').value.trim();
        const androidUrl = $('#editAndroidUrl').value.trim();

        // Get geo-targets (filter out empty URLs)
        const geoTargets = {};
        Object.entries(editGeoTargets).forEach(([code, url]) => {
            if (url && url.trim()) {
                geoTargets[code] = url.trim();
            }
        });
        const hasGeoTargets = Object.keys(geoTargets).length > 0;

        const updateData = {};
        if (longUrl) updateData.long_url = longUrl;

        // Always send smart_link_config if any of the fields are set
        if (iosUrl || androidUrl || hasGeoTargets) {
            updateData.smart_link_config = {
                ios_url: iosUrl || undefined,
                android_url: androidUrl || undefined,
                default_url: longUrl,
                geo_targets: hasGeoTargets ? geoTargets : undefined
            };
        } else {
            // Clear smart link config if all fields are empty
            updateData.smart_link_config = null;
        }

        try {
            showLoading();
            await Request.patch(`/links/${state.editingLink}`, updateData);

            TG.haptic.notification('success');
            UI.toast('Ссылка обновлена', { type: 'success' });

            closeEditModal();

            // Reload stats
            await openLinkStats(state.editingLink);

        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to update link:', error);
                handleAPIError(error, 'Не удалось обновить');
            }
        } finally {
            hideLoading();
        }
    }

    function initEditModal() {
        const modal = $('#editModal');
        if (!modal) return;

        modal.querySelector('.close-btn')?.addEventListener('click', closeEditModal);
        modal.addEventListener('click', (e) => {
            if (e.target === modal) closeEditModal();
        });

        const form = $('#editLinkForm');
        if (form) {
            form.addEventListener('submit', handleUpdateLink);
        }

        // Geo-targeting: add country button
        const addGeoBtn = $('#addEditGeo');
        if (addGeoBtn) {
            addGeoBtn.addEventListener('click', () => {
                addGeoTargetFromSelect('#editGeoSelect', editGeoTargets, renderEditGeoTargets);
            });
        }
    }

    // ========================================
    // QR CODE (Sprint 3)
    // ========================================

    function generateQR(shortUrl) {
        const canvas = $('#qrCanvas');
        if (!canvas || typeof qrcode === 'undefined') return;

        try {
            const qr = qrcode(0, 'M');
            qr.addData(shortUrl);
            qr.make();

            const ctx = canvas.getContext('2d');
            const cellSize = 6;
            const size = qr.getModuleCount() * cellSize;
            const padding = 16;

            canvas.width = size + padding * 2;
            canvas.height = size + padding * 2;

            // White background
            ctx.fillStyle = '#ffffff';
            ctx.fillRect(0, 0, canvas.width, canvas.height);

            // Draw QR
            for (let row = 0; row < qr.getModuleCount(); row++) {
                for (let col = 0; col < qr.getModuleCount(); col++) {
                    ctx.fillStyle = qr.isDark(row, col) ? '#000000' : '#ffffff';
                    ctx.fillRect(
                        padding + col * cellSize,
                        padding + row * cellSize,
                        cellSize,
                        cellSize
                    );
                }
            }

            // Show QR section
            const qrSection = canvas.closest('.qr-section');
            if (qrSection) qrSection.style.display = 'block';

        } catch (err) {
            console.error('QR generation failed:', err);
        }
    }

    function downloadQR() {
        const canvas = $('#qrCanvas');
        if (!canvas) return;

        TG.haptic.impact('medium');

        const link = document.createElement('a');
        link.download = `qr-${state.currentLink || 'link'}.png`;
        link.href = canvas.toDataURL('image/png');
        link.click();

        UI.toast('QR-код скачан', { type: 'success', duration: 2000 });
    }

    // ========================================
    // GEO STATS (Sprint 3)
    // ========================================

    function renderGeoStats(data) {
        const container = $('#countryList');
        if (!container) return;

        const section = container.closest('.geo-stats');

        if (!data || data.length === 0) {
            if (section) section.style.display = 'none';
            return;
        }

        if (section) section.style.display = 'block';

        container.innerHTML = data.map(item => `
            <div class="country-item">
                <span class="country-flag">${getCountryFlag(item.country)}</span>
                <span class="country-name">${item.country === 'Unknown' ? 'Неизвестно' : item.country}</span>
                <span class="country-count">${formatNumber(item.count)}</span>
            </div>
        `).join('');
    }

    // ========================================
    // CAMPAIGNS (UTM Analytics)
    // ========================================

    // State for campaigns
    let campaignsData = null;
    let templatesData = [];

    async function loadCampaigns() {
        try {
            showLoading();
            const [overview, templates] = await Promise.all([
                Request.get('/campaigns'),
                Request.get('/templates')
            ]);

            campaignsData = overview;
            templatesData = templates.templates || [];

            renderCampaignsOverview();
            renderTemplates();
        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to load campaigns:', error);
            }
        } finally {
            hideLoading();
        }
    }

    function renderCampaignsOverview() {
        if (!campaignsData) return;

        // Update total clicks
        const clicksEl = $('#campaignClicks');
        if (clicksEl) {
            clicksEl.textContent = formatNumber(campaignsData.total_clicks || 0);
        }

        // Render top campaigns
        renderBreakdownList('#topCampaigns', campaignsData.top_campaigns || []);

        // Render top sources
        renderBreakdownList('#topSources', campaignsData.top_sources || []);

        // Render top mediums
        renderBreakdownList('#topMediums', campaignsData.top_mediums || []);
    }

    function renderBreakdownList(selector, data) {
        const container = $(selector);
        if (!container) return;

        if (!data || data.length === 0) {
            container.innerHTML = '<div class="empty-state small">Нет данных</div>';
            return;
        }

        container.innerHTML = data.map(item => `
            <div class="breakdown-item">
                <span class="breakdown-name">${item.name || '(пусто)'}</span>
                <span class="breakdown-count">${formatNumber(item.count)}</span>
            </div>
        `).join('');
    }

    function renderTemplates() {
        const container = $('#utmTemplates');
        if (!container) return;

        if (!templatesData || templatesData.length === 0) {
            container.innerHTML = '<div class="empty-state small">Нет шаблонов</div>';
            return;
        }

        container.innerHTML = templatesData.map(t => {
            const isSystem = t.is_system;
            const icon = isSystem ? '📌' : '⭐';
            return `
                <div class="template-chip ${isSystem ? 'system' : 'user'}" data-id="${t.id}" data-template='${JSON.stringify(t)}'>
                    <span class="template-icon">${icon}</span>
                    <span class="template-name">${t.name}</span>
                    ${!isSystem ? `<button class="template-delete" data-id="${t.id}">✕</button>` : ''}
                </div>
            `;
        }).join('');

        // Attach click handlers
        container.querySelectorAll('.template-chip').forEach(chip => {
            chip.addEventListener('click', (e) => {
                // Don't trigger if clicking delete button
                if (e.target.closest('.template-delete')) return;

                const templateData = JSON.parse(chip.dataset.template);
                copyTemplateToClipboard(templateData);
            });
        });

        // Attach delete handlers
        container.querySelectorAll('.template-delete').forEach(btn => {
            btn.addEventListener('click', async (e) => {
                e.stopPropagation();
                const id = btn.dataset.id;
                await deleteTemplate(id);
            });
        });
    }

    function copyTemplateToClipboard(template) {
        // Build UTM query string
        const params = [];
        if (template.utm_source) params.push(`utm_source=${encodeURIComponent(template.utm_source)}`);
        if (template.utm_medium) params.push(`utm_medium=${encodeURIComponent(template.utm_medium)}`);
        if (template.utm_campaign) params.push(`utm_campaign=${encodeURIComponent(template.utm_campaign)}`);
        if (template.utm_content) params.push(`utm_content=${encodeURIComponent(template.utm_content)}`);
        if (template.utm_term) params.push(`utm_term=${encodeURIComponent(template.utm_term)}`);

        const utmString = params.join('&');
        copyToClipboard(utmString);
        UI.toast(`UTM скопирован: ${template.name}`, { type: 'success', duration: 2000 });
    }

    async function deleteTemplate(id) {
        const confirmed = await TG.showConfirm('Удалить этот шаблон?');
        if (!confirmed) return;

        try {
            await Request.delete(`/templates/${id}`);
            TG.haptic.notification('success');
            UI.toast('Шаблон удалён', { type: 'success' });
            // Reload templates
            loadCampaigns();
        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to delete template:', error);
                UI.toast('Ошибка удаления', { type: 'error' });
            }
        }
    }

    // Template modal
    function openTemplateModal() {
        const modal = $('#templateModal');
        if (!modal) return;

        // Reset form
        $('#templateName').value = '';
        $('#templateSource').value = '';
        $('#templateMedium').value = '';
        $('#templateCampaign').value = '';
        $('#templateContent').value = '';
        $('#templateTerm').value = '';

        modal.classList.add('show');
        TG.showBackButton();
    }

    function closeTemplateModal() {
        const modal = $('#templateModal');
        if (modal) modal.classList.remove('show');
    }

    async function handleCreateTemplate(e) {
        e.preventDefault();

        const name = $('#templateName').value.trim();
        if (!name) {
            UI.toast('Введите название', { type: 'error' });
            return;
        }

        try {
            showLoading();
            await Request.post('/templates', {
                name: name,
                utm_source: $('#templateSource').value.trim(),
                utm_medium: $('#templateMedium').value.trim(),
                utm_campaign: $('#templateCampaign').value.trim(),
                utm_content: $('#templateContent').value.trim(),
                utm_term: $('#templateTerm').value.trim()
            });

            TG.haptic.notification('success');
            UI.toast('Шаблон создан!', { type: 'success' });

            closeTemplateModal();
            loadCampaigns();
        } catch (error) {
            if (error.name !== 'AbortError') {
                console.error('Failed to create template:', error);
                handleAPIError(error, 'Ошибка создания');
            }
        } finally {
            hideLoading();
        }
    }

    function initTemplateModal() {
        const modal = $('#templateModal');
        if (!modal) return;

        // Close button
        const closeBtn = $('#closeTemplateModal');
        if (closeBtn) {
            closeBtn.addEventListener('click', closeTemplateModal);
        }

        // Close on backdrop click
        modal.addEventListener('click', (e) => {
            if (e.target === modal) closeTemplateModal();
        });

        // Form submit
        const form = $('#createTemplateForm');
        if (form) {
            form.addEventListener('submit', handleCreateTemplate);
        }

        // Create template button
        const createBtn = $('#createTemplateBtn');
        if (createBtn) {
            createBtn.addEventListener('click', openTemplateModal);
        }
    }

    // Initialize
    function init() {
        // Initialize modules
        TG.init();
        UI.init();

        // Load saved filters from localStorage
        loadSavedFilters();

        updateUserInfo();
        initTabs();
        initSearch();
        initPagination();
        initModal();
        initPremiumModal();
        initFilters();
        initPeriodSwitcher();
        initExport();
        initEventsModal();

        // Sprint 3: Create/Edit modals
        initCreateModal();
        initEditModal();

        // Campaigns: Template modal
        initTemplateModal();

        // QR download button
        const downloadQrBtn = $('#downloadQr');
        if (downloadQrBtn) {
            downloadQrBtn.addEventListener('click', downloadQR);
        }

        // Initialize Router (handles initial navigation)
        Router.init();

        // Load initial data
        loadOverview();
        loadTags();

        // Check notification permission (with delay for better UX)
        setTimeout(() => checkNotificationPermission(), 1500);
    }

    // ============================================
    // Notification Permission Prompt
    // ============================================

    function checkNotificationPermission() {
        // Only ask authenticated users who haven't been asked before
        if (!TG.hasValidAuth()) return;

        const asked = localStorage.getItem('notification_asked');
        if (asked) return;

        showNotifyPermissionModal();
    }

    function showNotifyPermissionModal() {
        const modal = $('#notifyPermissionModal');
        if (!modal) return;

        modal.classList.add('active');
        TG.haptic.impact('medium');

        // Handle "Yes" button
        const yesBtn = $('#notifyPermissionYes');
        if (yesBtn) {
            yesBtn.onclick = async () => {
                await setAllNotifications(true);
                hideNotifyPermissionModal();
                TG.haptic.notification('success');
            };
        }

        // Handle "No" button
        const noBtn = $('#notifyPermissionNo');
        if (noBtn) {
            noBtn.onclick = async () => {
                await setAllNotifications(false);
                hideNotifyPermissionModal();
            };
        }
    }

    function hideNotifyPermissionModal() {
        const modal = $('#notifyPermissionModal');
        if (modal) {
            modal.classList.remove('active');
        }
        // Mark as asked
        localStorage.setItem('notification_asked', 'true');
    }

    async function setAllNotifications(enabled) {
        try {
            const settings = {
                enabled: enabled,
                events: {
                    spike: enabled,
                    milestone: enabled,
                    security: enabled,
                    expiring: enabled,
                    first_click: enabled,
                    geo_new: enabled,
                    ref_new: enabled
                }
            };

            await Request.put('/settings/notifications', settings);

            console.log('[Link19] Notifications set to:', enabled);
        } catch (err) {
            console.error('Failed to set notifications:', err);
        }
    }

    // Filter and sort controls
    function initFilters() {
        // Status filter chips (if they exist in HTML)
        $$('.filter-chip[data-status]').forEach(chip => {
            // Set initial active state from saved filters
            if (chip.dataset.status === state.statusFilter) {
                chip.classList.add('active');
            }

            chip.addEventListener('click', () => {
                // Toggle filter
                const status = chip.dataset.status;
                if (state.statusFilter === status) {
                    state.statusFilter = '';
                    chip.classList.remove('active');
                } else {
                    $$('.filter-chip[data-status]').forEach(c => c.classList.remove('active'));
                    state.statusFilter = status;
                    chip.classList.add('active');
                }
                saveFilters();
                loadLinks();
            });
        });

        // Sort select (if exists)
        const sortSelect = $('#sortSelect');
        if (sortSelect) {
            // Set initial value from saved filters
            sortSelect.value = state.sortBy;

            sortSelect.addEventListener('change', () => {
                state.sortBy = sortSelect.value;
                saveFilters();
                loadLinks();
                TG.haptic.selection();
            });
        }
    }

    // Start app when DOM is ready
    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', init);
    } else {
        init();
    }
})();
