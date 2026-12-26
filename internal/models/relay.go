package models

import "errors"

// ErrPostUnconfirmed marks a relay post that failed without a clear no: the other service (Discord,
// Slack, Buzz) may have taken the message although its answer never came (a timeout after sending,
// a 5xx). Sending such a post again later could show it twice, so its claim is kept; any other
// failure lets a later hook claim the post again.
var ErrPostUnconfirmed = errors.New("the message may have been posted")
