//! Lets the DLL of a mod take arguments from Lua and return values to it.
//!
//! ```ignore
//! mtmod::function!(add, |lua| Ok(lua.integer(1)? + lua.integer(2)?));
//! ```
//!
//! An `Err` or a panic reaches Lua as `nil, message`. The contract behind this crate is
//! `native/mtmod.h`; the rules are in `docs/native-mods.md`.
use std::ffi::{CStr, c_char, c_int, c_void};
use std::panic::{catch_unwind, AssertUnwindSafe};
use std::sync::atomic::{AtomicPtr, Ordering};

const CONTRACT: i32 = 1;
const NIL: c_int = 0;
const TEXT: c_int = 1;
const INTEGER: c_int = 2;
const NUMBER: c_int = 3;
const BOOLEAN: c_int = 4;

/// `mtmod_value`: what goes between Lua and the DLL. Make one with `into()`.
#[repr(C)]
pub struct Value {
    kind: i32,
    boolean: i32,
    integer: i64,
    number: f64,
    text: *const c_char,
    size: usize,
}

type RawCall = *mut c_void;
type Body = extern "C" fn(RawCall, *mut c_void);

#[doc(hidden)]
#[repr(C)]
pub struct Api {
    contract: i32,
    run: extern "C" fn(*mut c_void, Body, *mut c_void) -> c_int,
    count: extern "C" fn(RawCall) -> c_int,
    get: extern "C" fn(RawCall, c_int, c_int, *mut Value) -> c_int,
    push: extern "C" fn(RawCall, *const Value),
    call: extern "C" fn(RawCall, c_int, *const Value, c_int) -> c_int,
    fail: extern "C" fn(RawCall, *const c_char, usize),
    failed: extern "C" fn(RawCall) -> c_int,
    mod_root: *const c_char,
    data_root: *const c_char,
}

static API: AtomicPtr<Api> = AtomicPtr::new(std::ptr::null_mut());

/// The host calls it when Lua loads the first function of the DLL.
#[no_mangle]
pub extern "C" fn mtmod_init(api: *const Api) -> *const c_char {
    if unsafe { (*api).contract } < CONTRACT {
        return c"the DLL was built for a newer Federation, update it with mtpm".as_ptr();
    }
    API.store(api.cast_mut(), Ordering::Release);
    std::ptr::null()
}

/// The folder of the mod, once Lua has loaded the first function.
pub fn mod_root() -> String {
    folder(|api| api.mod_root)
}
/// The folder for the data of the mod, once Lua has loaded the first function.
pub fn data_root() -> String {
    folder(|api| api.data_root)
}
fn folder(field: fn(&Api) -> *const c_char) -> String {
    let api = unsafe { API.load(Ordering::Acquire).as_ref() }.expect("Lua has not loaded this DLL");
    unsafe { CStr::from_ptr(field(api)) }.to_string_lossy().into_owned()
}

pub type Error = Box<dyn std::error::Error>;
pub type Result<T> = std::result::Result<T, Error>;

/// One call from Lua.
pub struct Lua {
    api: &'static Api,
    call: RawCall,
}

impl Lua {
    /// Where `call` leaves the result of the Lua function.
    pub const RESULT: i32 = 0;

    /// How many arguments Lua passed.
    pub fn count(&self) -> i32 {
        (self.api.count)(self.call)
    }
    /// False for nil and for an argument that was not passed.
    pub fn has(&self, index: i32) -> bool {
        (self.api.get)(self.call, index, NIL, std::ptr::null_mut()) == 0
    }
    /// The bytes of a text argument, counted from 1, or of `RESULT`.
    pub fn bytes(&self, index: i32) -> Result<Vec<u8>> {
        let value = self.get(index, TEXT)?;
        Ok(unsafe { std::slice::from_raw_parts(value.text.cast(), value.size) }.to_vec())
    }
    pub fn text(&self, index: i32) -> Result<String> {
        Ok(String::from_utf8(self.bytes(index)?)?)
    }
    pub fn integer(&self, index: i32) -> Result<i64> {
        Ok(self.get(index, INTEGER)?.integer)
    }
    pub fn number(&self, index: i32) -> Result<f64> {
        Ok(self.get(index, NUMBER)?.number)
    }
    pub fn boolean(&self, index: i32) -> Result<bool> {
        Ok(self.get(index, BOOLEAN)?.boolean != 0)
    }
    /// Calls the Lua function in an argument, with at most 4 values, and waits for it. Its
    /// first return value is then at `RESULT`.
    pub fn call(&self, function: i32, values: &[Value]) -> Result<()> {
        self.check((self.api.call)(self.call, function, values.as_ptr(), values.len() as c_int))
    }

    /// Adds return values; Lua gets them in this order, at most 8.
    pub fn push_all(&self, values: &[Value]) {
        values.iter().for_each(|value| (self.api.push)(self.call, value));
    }

    fn get(&self, index: i32, kind: c_int) -> Result<Value> {
        let mut value = Value::from(());
        self.check((self.api.get)(self.call, index, kind, &mut value))?;
        Ok(value)
    }
    /// The reason is already stored in the call, and the first one counts.
    fn check(&self, worked: c_int) -> Result<()> {
        if worked != 0 { Ok(()) } else { Err("the call failed".into()) }
    }
    fn fail(&self, message: &str) {
        (self.api.fail)(self.call, message.as_ptr().cast(), message.len())
    }
}

/// What a function can return to Lua: nothing or one value. For more, use `push_all`.
pub trait Returned {
    fn push(&self, lua: &Lua);
}
impl Returned for () {
    fn push(&self, _: &Lua) {}
}

macro_rules! values {
    ($($type:ty, $kind:expr, $value:ident => { $($field:ident : $from:expr),* };)*) => { $(
        impl From<$type> for Value {
            fn from($value: $type) -> Value {
                #[allow(clippy::needless_update)]
                Value { kind: $kind, $($field: $from,)* ..EMPTY }
            }
        }
    )* };
}
const EMPTY: Value = Value { kind: NIL, boolean: 0, integer: 0, number: 0.0, text: std::ptr::null(), size: 0 };
values! {
    (), NIL, _value => {};
    i64, INTEGER, value => { integer: value };
    f64, NUMBER, value => { number: value };
    bool, BOOLEAN, value => { boolean: value.into() };
}
/// Points at the text, so keep that alive until the value was used.
impl From<&str> for Value {
    fn from(value: &str) -> Value {
        value.as_bytes().into()
    }
}
impl From<&[u8]> for Value {
    fn from(value: &[u8]) -> Value {
        Value { kind: TEXT, text: value.as_ptr().cast(), size: value.len(), ..EMPTY }
    }
}
macro_rules! returned {
    ($($type:ty, $value:ident => $from:expr;)*) => { $(
        impl Returned for $type {
            fn push(&self, lua: &Lua) {
                let $value = self;
                lua.push_all(&[$from.into()])
            }
        }
    )* };
}
returned! {
    i64, value => *value;
    f64, value => *value;
    bool, value => *value;
    &str, value => *value;
    String, value => value.as_str();
    Vec<u8>, value => value.as_slice();
}

#[doc(hidden)]
pub fn run<R: Returned, F: Fn(&Lua) -> Result<R>>(state: *mut c_void, body: F) -> c_int {
    extern "C" fn inside<R: Returned, F: Fn(&Lua) -> Result<R>>(call: RawCall, body: *mut c_void) {
        let lua = Lua { api: unsafe { &*API.load(Ordering::Acquire) }, call };
        match catch_unwind(AssertUnwindSafe(|| unsafe { &*body.cast::<F>() }(&lua))) {
            Ok(Ok(result)) => result.push(&lua),
            Ok(Err(problem)) => lua.fail(&problem.to_string()),
            Err(panic) => lua.fail(match (panic.downcast_ref::<&str>(), panic.downcast_ref::<String>()) {
                (Some(text), _) => text,
                (_, Some(text)) => text,
                _ => "the Rust code panicked",
            }),
        }
    }
    match unsafe { API.load(Ordering::Acquire).as_ref() } {
        Some(api) => (api.run)(state, inside::<R, F>, (&raw const body).cast_mut().cast()),
        None => 0, // the host is older than mtmod.dll
    }
}

/// `function!(name, |lua| Ok(value))` exports a function that Lua can load by name.
#[macro_export]
macro_rules! function {
    ($name:ident, $body:expr) => {
        #[no_mangle]
        pub extern "C" fn $name(state: *mut std::ffi::c_void) -> std::ffi::c_int {
            $crate::run(state, $body)
        }
    };
}

/// `shutdown!(|| Ok(()))` says what the DLL does before a hot reload replaces it: stop and
/// join its threads, close its files. An `Err` refuses the reload and this copy stays in
/// use, so fail before you stop anything. Once it has worked, another call does nothing. It
/// is also called once when the game quits in an orderly way.
#[macro_export]
macro_rules! shutdown {
    ($body:expr) => {
        #[no_mangle]
        pub extern "C" fn mtmod_shutdown(state: *mut std::ffi::c_void) -> std::ffi::c_int {
            static DONE: std::sync::Mutex<bool> = std::sync::Mutex::new(false);
            $crate::run(state, |_| {
                let mut done = DONE.lock().unwrap_or_else(|poisoned| poisoned.into_inner());
                if !*done {
                    let body: fn() -> $crate::Result<()> = $body;
                    body()?;
                    *done = true;
                }
                Ok(())
            })
        }
    };
}
