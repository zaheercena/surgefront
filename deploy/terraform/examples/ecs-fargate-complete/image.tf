data "aws_region" "current" {}

locals {
  root = abspath("${path.module}/../../../..")
  image_inputs = sort(concat(
    ["Dockerfile", "go.mod", "go.sum"],
    tolist(fileset(local.root, "cmd/**")),
    tolist(fileset(local.root, "internal/**")),
    tolist(fileset(local.root, "migrations/**")),
  ))
  image_hash = sha256(join("", [for file in local.image_inputs : filesha256("${local.root}/${file}")]))
  image      = "${aws_ecr_repository.surgefront.repository_url}:${var.image_tag}"
}

resource "aws_ecr_repository" "surgefront" {
  name         = var.name
  force_delete = true
}

resource "terraform_data" "image" {
  triggers_replace = local.image_hash

  depends_on = [aws_ecr_repository.surgefront]

  lifecycle {
    precondition {
      condition     = fileexists("${local.root}/Dockerfile")
      error_message = "The image build expects the repository Dockerfile four directories above this example."
    }
  }

  provisioner "local-exec" {
    interpreter = ["/bin/bash", "-c"]
    command     = <<-EOT
      set -euo pipefail
      aws ecr get-login-password --region "$AWS_REGION" | docker login --username AWS --password-stdin "$REGISTRY"
      docker build --platform linux/amd64 -t "$IMAGE" "$ROOT"
      docker push "$IMAGE"
    EOT
    environment = {
      AWS_REGION = data.aws_region.current.name
      REGISTRY   = split("/", aws_ecr_repository.surgefront.repository_url)[0]
      IMAGE      = local.image
      ROOT       = local.root
    }
  }
}
