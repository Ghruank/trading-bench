use std::cmp::{min, Reverse};
use std::collections::{BTreeMap, HashMap, VecDeque};

use crate::types::{Fill, Instruction, RestingOrder, Side};

/// Tracks where a resting order lives so cancels are O(log n).
#[derive(Clone, Copy)]
struct Location {
    side: Side,
    price: u64,
}

/// A single-symbol FIFO price-time priority order book.
///
/// - **Bids** are stored under `Reverse<price>` so `BTreeMap` iteration gives
///   the highest bid first.
/// - **Asks** are stored under plain `price` so `BTreeMap` iteration gives the
///   lowest ask first.
/// - Within each price level orders are queued in a `VecDeque` (push_back on
///   arrival, pop_front on match) to enforce strict time priority.
pub struct OrderBook {
    bids: BTreeMap<Reverse<u64>, VecDeque<RestingOrder>>,
    asks: BTreeMap<u64, VecDeque<RestingOrder>>,
    // order_id → location, for O(1) cancel lookup
    index: HashMap<String, Location>,
}

impl Default for OrderBook {
    fn default() -> Self {
        Self::new()
    }
}

impl OrderBook {
    pub fn new() -> Self {
        Self {
            bids: BTreeMap::new(),
            asks: BTreeMap::new(),
            index: HashMap::new(),
        }
    }

    /// Process one instruction and return any fills it generated.
    pub fn process(&mut self, instruction: Instruction) -> Vec<Fill> {
        match instruction {
            Instruction::Limit { order_id, side, price, quantity } => {
                self.limit(order_id, side, price, quantity)
            }
            Instruction::Market { order_id, side, quantity } => {
                self.market(order_id, side, quantity)
            }
            Instruction::Cancel { order_id } => {
                self.cancel(&order_id);
                vec![]
            }
        }
    }

    // ── Limit ────────────────────────────────────────────────────────────────

    fn limit(&mut self, order_id: String, side: Side, price: u64, quantity: u64) -> Vec<Fill> {
        let (fills, remaining) = match side {
            Side::Buy  => self.match_asks(&order_id, price, quantity, true),
            Side::Sell => self.match_bids(&order_id, price, quantity, true),
        };

        if remaining > 0 {
            // Clone into the index; move the original into the book.
            self.index.insert(order_id.clone(), Location { side, price });
            let resting = RestingOrder { order_id, quantity: remaining };
            match side {
                Side::Buy  => self.bids.entry(Reverse(price)).or_default().push_back(resting),
                Side::Sell => self.asks.entry(price).or_default().push_back(resting),
            }
        }

        fills
    }

    // ── Market ───────────────────────────────────────────────────────────────

    fn market(&mut self, order_id: String, side: Side, quantity: u64) -> Vec<Fill> {
        // Price limit is irrelevant: use the extreme sentinel so every level qualifies.
        let (fills, _unfilled) = match side {
            Side::Buy  => self.match_asks(&order_id, u64::MAX, quantity, false),
            Side::Sell => self.match_bids(&order_id, 0, quantity, false),
        };
        // Market orders never rest; any unfilled quantity is discarded.
        fills
    }

    // ── Cancel ───────────────────────────────────────────────────────────────

    fn cancel(&mut self, order_id: &str) {
        let loc = match self.index.remove(order_id) {
            Some(l) => l,
            None => return, // unknown or already fully filled
        };
        match loc.side {
            Side::Buy => {
                if let Some(level) = self.bids.get_mut(&Reverse(loc.price)) {
                    level.retain(|o| o.order_id != order_id);
                    if level.is_empty() {
                        self.bids.remove(&Reverse(loc.price));
                    }
                }
            }
            Side::Sell => {
                if let Some(level) = self.asks.get_mut(&loc.price) {
                    level.retain(|o| o.order_id != order_id);
                    if level.is_empty() {
                        self.asks.remove(&loc.price);
                    }
                }
            }
        }
    }

    // ── Core matching ────────────────────────────────────────────────────────

    /// Match a buy taker against the ask side.
    ///
    /// When `is_limit` is true only asks with `ask_price <= price_limit` are
    /// considered. When false (market order) every ask qualifies.
    ///
    /// Returns `(fills, remaining_quantity)`.
    fn match_asks(
        &mut self,
        taker_id: &str,
        price_limit: u64,
        quantity: u64,
        is_limit: bool,
    ) -> (Vec<Fill>, u64) {
        let mut fills = Vec::new();
        let mut remaining = quantity;
        let mut exhausted: Vec<String> = Vec::new();

        // Walk price levels lazily from the best (lowest) ask, stopping the
        // moment the taker is filled. Peeking the best key is O(log n) and we
        // only touch levels we actually consume, so crossing k levels costs
        // O(k log n). Collecting all eligible levels up front (and a whole-book
        // `retain` afterwards) made every order O(book size) instead — i.e.
        // O(n²) overall on a book with many distinct price levels.
        while remaining > 0 {
            let ask_price = match self.asks.keys().next().copied() {
                Some(p) => p,
                None => break, // ask side empty
            };
            if is_limit && ask_price > price_limit {
                break; // best ask is above the taker's limit; nothing crosses
            }

            let emptied = {
                let level = self.asks.get_mut(&ask_price).expect("key just observed");
                drain_level(level, taker_id, ask_price, &mut remaining, &mut fills, &mut exhausted);
                level.is_empty()
            };
            if emptied {
                self.asks.remove(&ask_price);
            }
        }

        for id in exhausted {
            self.index.remove(&id);
        }

        (fills, remaining)
    }

    /// Match a sell taker against the bid side.
    ///
    /// When `is_limit` is true only bids with `bid_price >= price_limit` are
    /// considered. When false (market order) every bid qualifies.
    fn match_bids(
        &mut self,
        taker_id: &str,
        price_limit: u64,
        quantity: u64,
        is_limit: bool,
    ) -> (Vec<Fill>, u64) {
        let mut fills = Vec::new();
        let mut remaining = quantity;
        let mut exhausted: Vec<String> = Vec::new();

        // Same lazy walk as match_asks. bids are keyed by Reverse<u64>, so the
        // first BTreeMap key is the highest actual bid (the best price).
        while remaining > 0 {
            let bid_price = match self.bids.keys().next().copied() {
                Some(Reverse(p)) => p,
                None => break, // bid side empty
            };
            if is_limit && bid_price < price_limit {
                break; // best bid is below the taker's limit; nothing crosses
            }

            let emptied = {
                let level = self.bids.get_mut(&Reverse(bid_price)).expect("key just observed");
                drain_level(level, taker_id, bid_price, &mut remaining, &mut fills, &mut exhausted);
                level.is_empty()
            };
            if emptied {
                self.bids.remove(&Reverse(bid_price));
            }
        }

        for id in exhausted {
            self.index.remove(&id);
        }

        (fills, remaining)
    }
}

// ── Helpers ──────────────────────────────────────────────────────────────────

/// FIFO-drain one price level against a taker.
///
/// Mutates `level` in place (partial fills leave the front order shrunk).
/// Appends IDs of fully-consumed makers to `exhausted` for index cleanup by
/// the caller — separating that concern keeps this function free of `HashMap`
/// borrows, which lets the compiler see that `self.asks`/`self.bids` and
/// `self.index` are independent borrows.
///
/// `taker_id` is `&str` rather than `String` because it is reused across
/// every maker in the loop without consuming ownership.
fn drain_level(
    level: &mut VecDeque<RestingOrder>,
    taker_id: &str,
    exec_price: u64,
    remaining: &mut u64,
    fills: &mut Vec<Fill>,
    exhausted: &mut Vec<String>,
) {
    while *remaining > 0 {
        let maker = match level.front_mut() {
            Some(o) => o,
            None => break,
        };

        let matched = min(*remaining, maker.quantity);
        fills.push(Fill {
            maker_order_id: maker.order_id.clone(),
            taker_order_id: taker_id.to_owned(),
            price: exec_price,
            quantity: matched,
        });

        maker.quantity -= matched;
        *remaining -= matched;

        if maker.quantity == 0 {
            exhausted.push(maker.order_id.clone());
            level.pop_front();
        }
    }
}

// ── Tests ─────────────────────────────────────────────────────────────────────

#[cfg(test)]
mod tests {
    use super::*;
    use crate::types::{Fill, Instruction, Side};

    // ── Constructors ─────────────────────────────────────────────────────────

    fn limit_buy(order_id: &str, price: u64, qty: u64) -> Instruction {
        Instruction::Limit { order_id: order_id.to_owned(), side: Side::Buy, price, quantity: qty }
    }

    fn limit_sell(order_id: &str, price: u64, qty: u64) -> Instruction {
        Instruction::Limit { order_id: order_id.to_owned(), side: Side::Sell, price, quantity: qty }
    }

    fn market_buy(order_id: &str, qty: u64) -> Instruction {
        Instruction::Market { order_id: order_id.to_owned(), side: Side::Buy, quantity: qty }
    }

    fn market_sell(order_id: &str, qty: u64) -> Instruction {
        Instruction::Market { order_id: order_id.to_owned(), side: Side::Sell, quantity: qty }
    }

    fn cancel(order_id: &str) -> Instruction {
        Instruction::Cancel { order_id: order_id.to_owned() }
    }

    fn fill(maker: &str, taker: &str, price: u64, qty: u64) -> Fill {
        Fill {
            maker_order_id: maker.to_owned(),
            taker_order_id: taker.to_owned(),
            price,
            quantity: qty,
        }
    }

    // ── Tests ─────────────────────────────────────────────────────────────────

    #[test]
    fn simple_limit_match() {
        let mut book = OrderBook::new();

        assert!(book.process(limit_sell("B1", 100, 10)).is_empty());

        assert_eq!(
            book.process(limit_buy("A1", 100, 10)),
            vec![fill("B1", "A1", 100, 10)],
        );
    }

    #[test]
    fn partial_fill_maker_stays_in_book() {
        let mut book = OrderBook::new();
        book.process(limit_sell("S1", 100, 10));

        let fills = book.process(limit_buy("B1", 100, 6));
        assert_eq!(fills, vec![fill("S1", "B1", 100, 6)]);

        let fills = book.process(limit_buy("B2", 100, 4));
        assert_eq!(fills, vec![fill("S1", "B2", 100, 4)]);

        assert!(book.process(limit_buy("B3", 100, 1)).is_empty());
    }

    #[test]
    fn price_time_priority_fifo_within_level() {
        let mut book = OrderBook::new();

        // Two asks at the same price; S1 arrived first.
        book.process(limit_sell("S1", 100, 5));
        book.process(limit_sell("S2", 100, 5));

        // First buy → must fill against S1 (earlier in time).
        let fills = book.process(limit_buy("B1", 100, 5));
        assert_eq!(fills, vec![fill("S1", "B1", 100, 5)]);

        // Second buy → must fill against S2.
        let fills = book.process(limit_buy("B2", 100, 5));
        assert_eq!(fills, vec![fill("S2", "B2", 100, 5)]);
    }

    #[test]
    fn market_order_against_empty_book_produces_no_fills() {
        let mut book = OrderBook::new();

        assert!(book.process(market_buy("M1", 10)).is_empty());
        assert!(book.process(market_sell("M2", 10)).is_empty());
    }

    #[test]
    fn cancel_removes_order_from_book() {
        let mut book = OrderBook::new();
        book.process(limit_sell("S1", 100, 10));

        book.process(cancel("S1"));

        assert!(book.process(limit_buy("B1", 100, 10)).is_empty());
    }

    #[test]
    fn execution_price_is_always_the_maker_price() {
        let mut book = OrderBook::new();

        book.process(limit_sell("S1", 100, 5));

        // Aggressive buy at 110 — should execute at 100 (the maker's price).
        let fills = book.process(limit_buy("B1", 110, 5));
        assert_eq!(fills, vec![fill("S1", "B1", 100, 5)]);
    }

    #[test]
    fn limit_buy_sweeps_multiple_ask_levels() {
        let mut book = OrderBook::new();

        book.process(limit_sell("S1", 100, 3));
        book.process(limit_sell("S2", 101, 3));
        book.process(limit_sell("S3", 102, 3)); // above the taker's limit

        // Buy 7 at limit 101: matches 3 @ 100 and 3 @ 101, leaving 1 unfilled.
        let fills = book.process(limit_buy("B1", 101, 7));
        assert_eq!(fills, vec![fill("S1", "B1", 100, 3), fill("S2", "B1", 101, 3)]);

        // S3 (at 102) must still be in the book.
        let fills = book.process(limit_buy("B2", 102, 3));
        assert_eq!(fills, vec![fill("S3", "B2", 102, 3)]);
    }

    #[test]
    fn market_buy_sweeps_entire_ask_side() {
        let mut book = OrderBook::new();

        book.process(limit_sell("S1", 99, 4));
        book.process(limit_sell("S2", 103, 4));

        let fills = book.process(market_buy("M1", 8));
        assert_eq!(fills, vec![fill("S1", "M1", 99, 4), fill("S2", "M1", 103, 4)]);
    }

    #[test]
    fn cancel_unknown_order_is_a_no_op() {
        let mut book = OrderBook::new();
        book.process(cancel("GHOST"));
    }

    #[test]
    fn partial_fill_taker_rests_remainder() {
        let mut book = OrderBook::new();

        book.process(limit_sell("S1", 100, 3));

        // Taker wants 10 → 3 fill, 7 rest as a bid at 100.
        let fills = book.process(limit_buy("B1", 100, 10));
        assert_eq!(fills, vec![fill("S1", "B1", 100, 3)]);

        // An incoming sell at 100 should match against the resting bid.
        let fills = book.process(limit_sell("S2", 100, 7));
        assert_eq!(fills, vec![fill("B1", "S2", 100, 7)]);
    }
}
