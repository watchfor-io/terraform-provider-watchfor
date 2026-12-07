# Every gRPC monitor whose name starts with "shop-".
list "watchfor_grpc_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every gRPC monitor with the tag "production".
list "watchfor_grpc_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
