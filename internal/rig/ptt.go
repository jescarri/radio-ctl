package rig

// Transmit safety model
//
// radio-ctl never keys the transmitter unless the operator starts the daemon
// with transmit explicitly enabled. Two independent interlocks enforce this:
//
//  1. Config.AllowTransmit (this package): Session.SetPTT, Session.SendRaw of
//     a PTT/CW frame, and switching VOX on are refused with ERJCTED before
//     any frame is built.
//  2. transport.NoTransmitGuard (the transport): even if a bug built a PTT or
//     CW frame, the link refuses to write it to the serial port.
//
// Reading the PTT state (C_CTL_PTT 0x1C 00 with no data) is always allowed:
// it is a query and cannot key the radio.
