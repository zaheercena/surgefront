provider "aws" {
  region = var.region
}

module "surgefront" {
  source = "../../modules/ecs"

  name                    = var.name
  vpc_id                  = var.vpc_id
  public_subnet_ids       = var.public_subnet_ids
  private_subnet_ids      = var.private_subnet_ids
  image                   = var.image
  certificate_arn         = var.certificate_arn
  allow_insecure_listener = var.allow_insecure_listener
  secrets                 = var.secrets
  enable_service          = var.enable_service
}
