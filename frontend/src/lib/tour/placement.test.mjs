import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { placeCard, unionBox } from './placement.ts';

const viewport = { w: 1200, h: 800 };
const card = { w: 350, h: 180 };

describe('placeCard', () => {
  it('centers the card when there is no target', () => {
    const p = placeCard(null, card, viewport, 'bottom');
    assert.equal(p.side, 'center');
    assert.equal(p.left, (1200 - 350) / 2);
    assert.equal(p.top, (800 - 180) / 2);
  });

  it('uses the preferred side when it fits', () => {
    const p = placeCard({ x: 500, y: 100, w: 200, h: 40 }, card, viewport, 'bottom');
    assert.equal(p.side, 'bottom');
    assert.equal(p.top, 100 + 40 + 14);
  });

  it('flips to the opposite side when preferred does not fit', () => {
    const p = placeCard({ x: 500, y: 700, w: 200, h: 40 }, card, viewport, 'bottom');
    assert.equal(p.side, 'top');
    assert.equal(p.top, 700 - 14 - 180);
  });

  it('keeps the card inside the viewport horizontally', () => {
    const p = placeCard({ x: 1150, y: 100, w: 40, h: 30 }, card, viewport, 'bottom');
    assert.equal(p.left, 1200 - 350 - 16);
  });

  it('overlays a screen-sized target at the far edge', () => {
    const p = placeCard({ x: 0, y: 0, w: 1200, h: 800 }, card, viewport, 'top');
    assert.equal(p.side, 'center');
    assert.ok(p.top >= 16 && p.top + 180 <= 800 - 16);
  });

  it('puts the card at the top edge when a tall target sits below center', () => {
    const p = placeCard({ x: 0, y: 50, w: 1200, h: 760 }, card, viewport, 'top');
    assert.equal(p.side, 'center');
    assert.equal(p.top, 16);
  });

  it('puts the card at the bottom edge when a tall target sits above center', () => {
    const p = placeCard({ x: 0, y: 0, w: 1200, h: 760 }, card, viewport, 'bottom');
    assert.equal(p.side, 'center');
    assert.equal(p.top, 800 - 180 - 16);
  });

  it('places the card to the right of an open column menu without overlapping it', () => {
    const menuBox = { x: 420, y: 470, w: 240, h: 140 };
    const p = placeCard(menuBox, card, viewport, 'right');
    assert.equal(p.side, 'right');
    assert.ok(p.left >= menuBox.x + menuBox.w + 14);
    assert.ok(p.left + card.w <= viewport.w - 16);
  });
});

describe('unionBox', () => {
  it('returns null for no visible boxes', () => {
    assert.equal(unionBox([{ x: 1, y: 1, w: 0, h: 0 }]), null);
  });

  it('wraps several boxes', () => {
    assert.deepEqual(
      unionBox([
        { x: 10, y: 10, w: 50, h: 20 },
        { x: 70, y: 5, w: 30, h: 40 }
      ]),
      { x: 10, y: 5, w: 90, h: 40 }
    );
  });
});
