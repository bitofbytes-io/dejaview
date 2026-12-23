// Drag and drop functionality for movie reordering within groups
(function() {
    'use strict';

    // Document listeners survive partial swaps and HTMX's serialized history.
    let drag = null;
    const saving = new Set();
    const staleGrids = new WeakSet();
    const dashboardReads = new WeakMap();
    let orderVersion = 0;

    document.addEventListener('dragstart', function(e) {
        const item = e.target.closest('.draggable-item');
        const grid = item?.closest('.sortable-grid');
        if (!grid) return;
        if (staleGrids.has(grid)) {
            e.preventDefault();
            requestRefresh();
            return;
        }
        if (saving.has(grid.dataset.group)) {
            e.preventDefault();
            return;
        }
        drag = { grid, item, next: item.nextElementSibling };
        item.classList.add('dragging');
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', item.dataset.entryId);
        if (e.target !== item) e.dataTransfer.setDragImage(item, 20, 20);
    });

    document.addEventListener('dragover', function(e) {
        if (!drag || !drag.grid.contains(e.target)) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = 'move';
        const over = e.target.closest('.draggable-item');
        if (!over || over === drag.item) return;

        const rect = over.getBoundingClientRect();
        const after = e.clientY > rect.top + rect.height / 2;
        drag.grid.insertBefore(drag.item, after ? over.nextSibling : over);
    });

    document.addEventListener('drop', function(e) {
        if (!drag || !drag.grid.contains(e.target)) return;
        e.preventDefault();
        const move = drag;
        drag = null;
        move.item.classList.remove('dragging');
        if (move.item.nextElementSibling !== move.next) saveOrder(move);
    });

    function restoreOrder({ grid, item, next }) {
        if (item.parentElement === grid && (!next || next.parentElement === grid)) {
            grid.insertBefore(item, next);
        }
    }

    function cancelDrag() {
        if (!drag) return;
        drag.item.classList.remove('dragging');
        restoreOrder(drag);
        drag = null;
    }

    document.addEventListener('dragend', cancelDrag);
    document.addEventListener('htmx:beforeCleanupElement', function(e) {
        if (drag && e.target === drag.grid) cancelDrag();
    });

    // Touch and keyboard users use the same version checks and recovery as a drag.
    document.addEventListener('click', e => {
        const toggle = e.target.closest('.reorder-toggle');
        if (toggle) {
            const active = toggle.closest('.group-section').classList.toggle('reordering');
            toggle.setAttribute('aria-pressed', String(active));
            toggle.textContent = active ? 'Done reordering' : 'Reorder tapes';
            return;
        }
        const button = e.target.closest('[data-move]');
        if (!button) return;
        const item = button.closest('.draggable-item');
        const grid = item.closest('.sortable-grid');
        if (saving.has(grid.dataset.group)) return;
        if (staleGrids.has(grid)) return requestRefresh();
        const next = item.nextElementSibling;
        const earlier = button.dataset.move === '-1';
        if (earlier ? !item.previousElementSibling : !next) return;
        grid.insertBefore(item, earlier ? item.previousElementSibling : next.nextElementSibling);
        // The button becomes hidden on reaching the end of the stack.
        const atEnd = earlier ? !item.previousElementSibling : !item.nextElementSibling;
        const focus = atEnd ? item.querySelector(earlier ? '[data-move="1"]' : '[data-move="-1"]') : button;
        focus.focus();
        saveOrder({ grid, item, next });
    });

    async function saveOrder(move) {
        const { grid } = move;
        const group = grid.dataset.group;
        saving.add(group);
        const items = grid.querySelectorAll('.draggable-item');
        const entryIds = Array.from(items, item => item.dataset.entryId);
        let response;
        try {
            response = await fetch('/api/groups/' + group + '/reorder', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ entry_ids: entryIds })
            });
        } catch (error) {
            console.error('Error saving order:', error);
        } finally {
            saving.delete(group);
        }
        orderVersion++;
        if (!grid.isConnected) {
            // Back may be rendering a dashboard read before this write finished.
            requestRefresh();
            return;
        }
        if (response?.ok) {
            grid.dispatchEvent(new CustomEvent('tapesReordered', { bubbles: true }));
            showToast('Order updated!', 'success');
            return;
        }
        restoreOrder(move);
        showToast(response?.status === 409
            ? 'This group changed, so here is the latest order'
            : 'Failed to save order', 'error');
        requestRefresh();
    }

    // A dashboard GET can start before the reorder commits but swap in after
    // its success response. Check each read, including recovery requests.
    document.addEventListener('htmx:beforeRequest', ({ detail }) => {
        if (detail.target === document.body || detail.target?.id === 'dashboard-content') {
            dashboardReads.set(detail.xhr, orderVersion);
        }
    });
    function outdated(xhr) {
        const version = dashboardReads.get(xhr);
        dashboardReads.delete(xhr);
        return version !== undefined && version < orderVersion;
    }

    document.addEventListener('htmx:afterSwap', ({ detail }) => {
        if (outdated(detail.xhr)) requestRefresh();
    });
    document.addEventListener('htmx:historyCacheMiss', ({ detail }) => {
        dashboardReads.set(detail.xhr, orderVersion);
    });
    document.addEventListener('htmx:historyCacheMissLoad', ({ detail }) => {
        // This is the last event carrying the specific history XHR. HTMX
        // swaps its response synchronously before notifying historyRestore.
        if (outdated(detail.xhr)) {
            document.addEventListener('htmx:historyRestore', requestRefresh, { once: true });
        }
    });
    document.addEventListener('htmx:historyRestore', ({ detail }) => {
        // Cached HTML can predate both the current order and the person filter.
        if (detail.item) requestRefresh();
    });

    function requestRefresh() {
        if (!document.getElementById('dashboard-content')) return;
        cancelDrag();
        document.querySelectorAll('.sortable-grid').forEach(grid => staleGrids.add(grid));
        document.body.dispatchEvent(new CustomEvent('refreshGroups'));
    }

    document.addEventListener('htmx:afterRequest', ({ detail }) => {
        if (detail.target?.id === 'dashboard-content' && detail.target.isConnected && !detail.successful) {
            const grid = detail.target.querySelector('.sortable-grid');
            showToast(staleGrids.has(grid)
                ? 'Could not reload the order. Drag again to retry or reload the page.'
                : 'Could not refresh the dashboard. Reload the page to retry.', 'error');
        }
    });

    function showToast(message, type) {
        document.body.dispatchEvent(new CustomEvent('showToast', {
            detail: { message: message, type: type }
        }));
    }

})();
