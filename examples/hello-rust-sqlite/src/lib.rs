//! The DLL of the hello-rust-sqlite example: counts calls, and a thread of its own saves
//! the total to a SQLite database, so that the game never waits for the disk.
use rusqlite::Connection;
use std::sync::{mpsc, Mutex};
use std::thread::{self, JoinHandle};

struct Counter {
    total: i64,
    saves: mpsc::Sender<i64>,
    worker: JoinHandle<()>,
}
static COUNTER: Mutex<Option<Counter>> = Mutex::new(None);

// counter_start(folder) goes on from the total saved there.
mtmod::function!(counter_start, |lua| {
    let mut counter = COUNTER.lock().unwrap();
    if counter.is_some() {
        return Ok(());
    }
    let database = Connection::open(lua.text(1)? + "/counter.db")?;
    database.execute_batch(
        "CREATE TABLE IF NOT EXISTS counter (id INTEGER PRIMARY KEY, total INTEGER NOT NULL);
         INSERT OR IGNORE INTO counter VALUES (1, 0);",
    )?;
    let total = database.query_row("SELECT total FROM counter", [], |row| row.get(0))?;
    let (saves, changes) = mpsc::channel();
    // It must not touch Lua or the game. It ends when `saves` is gone, or if it cannot save;
    // both close the database.
    let worker = thread::spawn(move || {
        for total in changes {
            if database.execute("UPDATE counter SET total = ?1", [total]).is_err() {
                return;
            }
        }
    });
    *counter = Some(Counter { total, saves, worker });
    Ok(())
});

// counter_add() returns the total, this call included.
mtmod::function!(counter_add, |_| {
    let mut counter = COUNTER.lock().unwrap();
    let counter = counter.as_mut().ok_or("counter_start was not called")?;
    counter.saves.send(counter.total + 1).map_err(|_| "the database cannot be written")?;
    counter.total += 1;
    Ok(counter.total)
});

// Before a hot reload starts the next copy of this DLL, and when the game quits.
mtmod::shutdown!(|| {
    if let Some(Counter { saves, worker, .. }) = COUNTER.lock().unwrap().take() {
        drop(saves);
        let _ = worker.join(); // it saves the last total first
    }
    Ok(())
});
