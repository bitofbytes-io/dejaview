// Drag and drop functionality for movie reordering within groups
(function() {
    'use strict';

    // Document listeners survive partial swaps and HTMX's serialized history.
    let drag = null;
    const saving = new Set();

    document.addEventListener('dragstart', function(e) {
        const item = e.target.closest('.draggable-item');
        const grid = item?.closest('.sortable-grid');
        if (!grid) return;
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
        const { grid, item, next } = drag;
        drag = null;
        item.classList.remove('dragging');
        if (item.nextElementSibling !== next) saveOrder(grid, grid.dataset.group);
    });

    function cancelDrag() {
        if (!drag) return;
        const { grid, item, next } = drag;
        drag = null;
        item.classList.remove('dragging');
        if (item.parentElement === grid && (!next || next.parentElement === grid)) {
            grid.insertBefore(item, next);
        }
    }

    document.addEventListener('dragend', cancelDrag);
    document.addEventListener('htmx:beforeHistorySave', cancelDrag);

    function saveOrder(grid, groupNum) {
        saving.add(groupNum);
        const items = grid.querySelectorAll('.draggable-item');
        const entryIds = Array.from(items).map(item => item.dataset.entryId);

        fetch('/api/groups/' + groupNum + '/reorder', {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
            },
            body: JSON.stringify({ entry_ids: entryIds })
        })
        .then(response => {
            if (!response.ok) {
                // 409: the group changed since the page loaded.
                orderNotSaved(response.status === 409
                    ? 'This group changed, so here is the latest order'
                    : 'Failed to save order');
                return;
            }
            showToast('Order updated!', 'success');
        })
        .catch(error => {
            console.error('Error saving order:', error);
            orderNotSaved('Failed to save order');
        })
        .finally(() => saving.delete(groupNum));
    }

    // orderNotSaved reports the failure and reloads the groups, so the page
    // does not keep showing an order the server did not save.
    function orderNotSaved(message) {
        showToast(message, 'error');
        document.body.dispatchEvent(new CustomEvent('refreshGroups'));
    }

    function showToast(message, type) {
        document.body.dispatchEvent(new CustomEvent('showToast', {
            detail: { message: message, type: type }
        }));
    }

})();
