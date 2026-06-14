use std::io::{self, BufRead, Write};

use reference_engine::{types::Instruction, OrderBook};

/// Reads newline-delimited JSON instructions from stdin, processes each
/// through a single-symbol order book, and prints the resulting fills as a
/// JSON array on stdout.
///
/// Lines that are empty or start with `#` are silently skipped so the tool
/// can be driven by annotated scripts during development.
///
/// Example session:
///
/// ```
/// $ echo '{"type":"limit","order_id":1,"side":"sell","price":100,"quantity":10}' \
///   | cargo run --release
/// []
/// $ printf '{"type":"limit","order_id":1,"side":"sell","price":100,"quantity":10}\n
///           {"type":"limit","order_id":2,"side":"buy","price":100,"quantity":10}\n' \
///   | cargo run --release
/// []
/// [{"maker_order_id":1,"taker_order_id":2,"price":100,"quantity":10}]
/// ```
fn main() {
    let stdin = io::stdin();
    let stdout = io::stdout();
    let mut out = io::BufWriter::new(stdout.lock());
    let mut book = OrderBook::new();

    for (line_no, line) in stdin.lock().lines().enumerate() {
        let raw = match line {
            Ok(l) => l,
            Err(e) => {
                eprintln!("error reading line {}: {e}", line_no + 1);
                break;
            }
        };

        let trimmed = raw.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }

        let instruction: Instruction = match serde_json::from_str(trimmed) {
            Ok(i) => i,
            Err(e) => {
                eprintln!("parse error on line {}: {e}", line_no + 1);
                eprintln!("  input: {trimmed}");
                continue;
            }
        };

        let fills = book.process(instruction);

        // One JSON array per instruction, always printed (even if empty) so
        // output lines correspond 1-to-1 with non-blank input lines.
        let json = serde_json::to_string(&fills).expect("fill serialisation is infallible");
        writeln!(out, "{json}").unwrap();
    }
}
