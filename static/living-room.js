// The player is a progressive enhancement. Each tape is also a plain movie link.
(() => {
    'use strict';

    const pad = value => String(value).padStart(2, '0');
    // Only remember an entry id, never a group number that may have been compacted.
    const memoryKey = 'dejaview-tape';
    let addedTo = null;

    function loadTape(tape) {
        const deck = tape.closest('.dashboard');
        const screen = deck.querySelector('.glass');
        const data = tape.dataset;
        deck.querySelector('.tape[aria-current]')?.removeAttribute('aria-current');
        tape.setAttribute('aria-current', 'true');
        try {
            sessionStorage.setItem(memoryKey, tape.parentElement.dataset.entryId);
        } catch { /* Storage is optional. */ }

        // Discard the previous image, including any pending load/error events.
        screen.querySelector('img')?.remove();
        if (data.backdrop || data.poster) {
            const image = new Image();
            image.alt = '';
            image.onerror = () => {
                if (data.backdrop && data.poster && image.getAttribute('src') !== data.poster) {
                    image.src = data.poster;
                } else {
                    image.remove();
                }
            };
            image.src = data.backdrop || data.poster;
            screen.prepend(image);
        }
        screen.href = tape.href;
        deck.querySelector('.rate-movie').href = tape.href;
        screen.querySelector('.counter').textContent = 'SP  ' + tape.querySelector('.tape-number').textContent;
        screen.querySelector('strong').textContent = tape.querySelector('.tape-title').textContent;
        screen.querySelector('small').textContent = [
            data.picker && 'Picked by ' + data.picker, data.runtime
        ].filter(Boolean).join(' · ');
        deck.querySelector('.readout').textContent = data.year || '----';
        deck.querySelector('.playing-ratings').replaceChildren(...Array.from(
            tape.querySelector('.tape-ratings').children, badge => badge.cloneNode(true)
        ));
    }

    function chooseGroup(deck, tape) {
        const group = tape.closest('.group-section');
        const number = tape.closest('.tape-stack').dataset.group;
        for (const section of deck.querySelectorAll('.group-section')) {
            section.hidden = section !== group;
        }
        const selector = deck.querySelector('#view-group');
        selector.value = number;
        deck.querySelector('.group-name').textContent = selector.selectedOptions[0].textContent;
        const { count, capacity } = group.dataset;
        deck.querySelector('#pick-count').textContent = count + ' of ' + capacity + ' picks';
        deck.querySelector('.segments').replaceChildren(...Array.from({ length: Number(capacity) }, (_, i) => {
            const mark = document.createElement('i');
            if (i < count) mark.className = 'filled';
            return mark;
        }));
        const tapes = group.querySelectorAll('.tape');
        const total = Array.from(tapes).reduce((sum, item) => sum + Number(item.dataset.ratings), 0);
        const people = deck.querySelectorAll('.nudge-link').length;
        deck.querySelector('#rating-total').textContent = people ? total + ' / ' + tapes.length * people + ' ratings' : '';
        for (const control of deck.querySelectorAll('[data-deck]')) {
            control.hidden = tapes.length < 2;
        }
        loadTape(tape);
    }

    function initDeck(deck) {
        let remembered;
        try {
            remembered = sessionStorage.getItem(memoryKey);
        } catch { /* Use the newest tape. */ }
        const cases = Array.from(deck.querySelectorAll('.tape-case'));
        const selected = addedTo
            ? cases.find(item => item.parentElement.dataset.group === addedTo)
            : cases.find(item => item.dataset.entryId === remembered);
        addedTo = null;
        if (!cases.length) {
            delete deck.dataset.ready;
            return;
        }
        chooseGroup(deck, (selected || cases[0]).querySelector('.tape'));
        // HTMX restores class attributes during settling. Keep player state separate.
        deck.dataset.ready = 'true';
    }

    function syncRating(input) {
        const controls = input.closest('.rating-controls');
        const number = controls.querySelector('.rating-input');
        const range = controls.querySelector('.rating-level');
        if (input === range) number.value = Number(range.value).toFixed(1);
        else range.value = number.value || '0';
        range.style.setProperty('--level', range.value * 10 + '%');
        range.setAttribute('aria-valuetext', number.value === '' ? 'Not rated' : number.value + ' out of 10');
        controls.closest('.rating-row').classList.toggle('rating-row-missing', number.value === '');
    }

    // HTMX can replace a whole page, just the dashboard contents, or one rating form.
    function mount() {
        const deck = document.getElementById('dashboard-content');
        if (deck) initDeck(deck);
        document.querySelectorAll('.rating-input').forEach(syncRating);
    }

    document.addEventListener('DOMContentLoaded', mount);
    document.addEventListener('htmx:afterSwap', ({ detail }) => {
        if (detail.target.id === 'dashboard-content' || detail.target.tagName === 'BODY') mount();
    });
    document.addEventListener('htmx:load', ({ detail }) => {
        detail.elt.querySelectorAll('.rating-input').forEach(syncRating);
    });
    document.addEventListener('htmx:historyRestore', mount);
    document.addEventListener('refreshGroups', event => {
        const dialog = event.target.closest('#add-movie');
        if (!dialog) return;
        // A stale group also triggers a refresh. Keep its error outside the
        // dialog, which will be removed when the dashboard is replaced.
        const feedback = dialog.querySelector('#search-feedback');
        document.getElementById('toast-container').append(...feedback.children);
        dialog.close();
    });
    document.addEventListener('htmx:afterRequest', ({ detail }) => {
        if (detail.successful && detail.elt.matches('.search-result-actions')) {
            // Remember only a committed add, not a rejected group number.
            addedTo = detail.requestConfig.parameters.group_number;
        }
        if (detail.failed && detail.target?.id === 'search-results') {
            detail.target.textContent = 'Search failed. Try again in a moment.';
        }
    });
    document.addEventListener('tapesReordered', event => {
        // A successful reorder saves descending positions for the complete group.
        // Filtered groups cannot be reordered.
        const numbers = event.target.querySelectorAll('.tape-number');
        numbers.forEach((number, i) => { number.textContent = pad(numbers.length - i); });
        const current = event.target.querySelector('.tape[aria-current]');
        if (current) loadTape(current);
    });
    document.addEventListener('input', event => {
        if (event.target.matches('.rating-level, .rating-input')) syncRating(event.target);
    });
    document.addEventListener('change', event => {
        if (event.target.id !== 'view-group') return;
        const section = document.getElementById('group-' + event.target.value);
        chooseGroup(event.target.closest('.dashboard'), section.querySelector('.tape'));
    });
    document.addEventListener('click', event => {
        const target = event.target;
        if (target.closest('.rating-clear')) {
            const field = target.closest('.rating-controls').querySelector('.rating-input');
            field.value = '';
            syncRating(field);
            field.focus();
            return;
        }
        const deck = document.getElementById('dashboard-content');
        if (!deck) return;
        if (target.closest('.add-movie')) {
            const view = deck.querySelector('#view-group');
            if (view) deck.querySelector('#add-group-select').value = view.value;
            deck.querySelector('#add-movie').showModal();
            return;
        }
        const tape = target.closest('.tape');
        if (tape && deck.dataset.ready && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
            if (tape.hasAttribute('aria-current')) return;
            event.preventDefault();
            loadTape(tape);
            const tv = deck.querySelector('.equipment');
            if (tv.getBoundingClientRect().top < -60) tv.scrollIntoView({ block: 'start' });
            return;
        }
        const button = target.closest('[data-deck]');
        if (!button) return;
        const current = deck.querySelector('.tape[aria-current]');
        const tapes = [...current.closest('.tape-stack').querySelectorAll('.tape')];
        let offset = button.dataset.deck === 'next' ? 1 : -1;
        if (button.dataset.deck === 'random') {
            offset = 1 + Math.floor(Math.random() * (tapes.length - 1));
        }
        loadTape(tapes[(tapes.indexOf(current) + offset + tapes.length) % tapes.length]);
    });
})();
