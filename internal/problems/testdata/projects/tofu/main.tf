resource "terraform_data" "example" {
  input = "value"
  foo   = "bar"
}

output "region" {
  value = var.region
}
