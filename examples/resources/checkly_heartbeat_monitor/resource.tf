resource "checkly_heartbeat_monitor" "example-heartbeat-monitor" {
  name      = "Example heartbeat monitor"
  activated = true
  heartbeat = {
    period      = 7
    period_unit = "days"
    grace       = 1
    grace_unit  = "days"
  }
  use_global_alert_settings = true
}

# Expect a ping at 15:00 Berlin time on every weekday, within 30 minutes
resource "checkly_heartbeat_monitor" "example-cron-heartbeat-monitor" {
  name      = "Example cron heartbeat monitor"
  activated = true
  heartbeat = {
    expression = "0 15 * * 1-5"
    timezone   = "Europe/Berlin"
    grace      = 30
    grace_unit = "minutes"
  }
  use_global_alert_settings = true
}
