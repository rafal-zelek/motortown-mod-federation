//! Every feature of this crate. runtime/tests/native/probe.cpp does the same in C++.
use mtmod::{Lua, Value};
use std::sync::atomic::{AtomicI64, Ordering};

static ATTEMPTS: AtomicI64 = AtomicI64::new(0);

mtmod::function!(echo, |lua| {
    let text = lua.bytes(1)?;
    lua.push_all(&[
        text.as_slice().into(),
        lua.integer(2)?.into(),
        lua.number(3)?.into(),
        lua.boolean(4)?.into(),
        ().into(),
        i64::from(lua.count()).into(),
        lua.has(5).into(),
    ]);
    Ok(())
});
mtmod::function!(apply, |lua| {
    lua.call(1, &[b"a\0b".as_slice().into(), 7_i64.into(), 1.5.into(), true.into()])?;
    lua.text(Lua::RESULT)
});
mtmod::function!(nine, |lua| {
    lua.push_all(&std::array::from_fn::<Value, 9, _>(|i| (i as i64).into()));
    Ok(())
});
mtmod::function!(folders, |lua| {
    lua.push_all(&[mtmod::mod_root().as_str().into(), mtmod::data_root().as_str().into()]);
    Ok(())
});
mtmod::function!(nothing, |_| Ok(()));
mtmod::function!(refuse, |_| Err::<(), _>("refused".into()));
mtmod::function!(raise, |_| -> mtmod::Result<()> { panic!("raised") });
mtmod::function!(shutdown_attempts, |_| Ok(ATTEMPTS.load(Ordering::Relaxed)));

mtmod::shutdown!(|| match ATTEMPTS.fetch_add(1, Ordering::Relaxed) {
    0 => Err("a job is still running".into()),
    1 => panic!("the socket is stuck"),
    _ => Ok(()),
});
