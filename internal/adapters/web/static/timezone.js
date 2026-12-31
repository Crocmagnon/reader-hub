// Tells the server the browser's time zone, in which it formats dates from the
// next page or fragment on.
"use strict";
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
if (zone) document.cookie = `tz=${zone}; Path=/web; Max-Age=31536000; Secure; SameSite=Lax`;
