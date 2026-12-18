// Drag and drop functionality for movie reordering within groups
(function() {
    'use strict';

    // Document listeners survive partial swaps and HTMX's serialized history.
    let drag = null;
    const saving = new Set();
    const staleGrids = new WeakSet();
    let refreshPending = false;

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
        const after = e.clientX > rect.left + rect.width / 2 || e.clientY > rect.top + rect.height / 2;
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
        if (!grid.isConnected) {
            // Back may be rendering a dashboard read before this write finished.
            requestRefresh();
            return;
        }
        if (response?.ok) {
            showToast('Order updated!', 'success');
            return;
        }
        restoreOrder(move);
        showToast(response?.status === 409
            ? 'This group changed, so here is the latest order'
            : 'Failed to save order', 'error');
        requestRefresh();
    }

    function requestRefresh() {
        refreshPending = true;
        refreshIfVisible();
    }

    // Keep stale grids read-only until HTMX replaces them with the saved order.
    function refreshIfVisible() {
        if (!refreshPending || !document.getElementById('dashboard-content')) return;
        refreshPending = false;
        cancelDrag();
        document.querySelectorAll('.sortable-grid').forEach(grid => staleGrids.add(grid));
        document.body.dispatchEvent(new CustomEvent('refreshGroups'));
    }

    document.addEventListener('htmx:historyRestore', refreshIfVisible);
    document.addEventListener('htmx:afterSwap', refreshIfVisible);

    function showToast(message, type) {
        document.body.dispatchEvent(new CustomEvent('showToast', {
            detail: { message: message, type: type }
        }));
    }

})();
