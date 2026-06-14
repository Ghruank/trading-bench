use serde::{Deserialize, Serialize};

/// Which side of the book an order belongs to.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Side {
    Buy,
    Sell,
}

/// An instruction submitted to the matching engine.
///
/// JSON representation uses `"type"` as the discriminant tag.
/// `order_id` is a free-form string so callers can use any ID scheme
/// (`"A1"`, `"42"`, UUIDs, etc.).
///
/// ```json
/// {"type":"limit",  "order_id":"A1", "side":"buy",  "price":100, "quantity":10}
/// {"type":"market", "order_id":"A2", "side":"sell", "quantity":5}
/// {"type":"cancel", "order_id":"A1"}
/// ```
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "lowercase")]
pub enum Instruction {
    Limit {
        order_id: String,
        side: Side,
        /// Integer price ticks (unitless; treat as the smallest price increment).
        price: u64,
        quantity: u64,
    },
    Market {
        order_id: String,
        side: Side,
        quantity: u64,
    },
    Cancel {
        /// The `order_id` of the resting order to remove.
        order_id: String,
    },
}

/// A single execution event produced when two orders are matched.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Fill {
    pub maker_order_id: String,
    pub taker_order_id: String,
    /// Always the resting (maker) order's price.
    pub price: u64,
    pub quantity: u64,
}

/// An order resting in the book, waiting to be matched.
#[derive(Debug, Clone)]
pub(crate) struct RestingOrder {
    pub order_id: String,
    pub quantity: u64,
}
